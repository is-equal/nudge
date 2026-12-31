package fsops

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/is-equal/nudge/internal/contract"
)

type readIn struct {
	Items           []readItem `json:"items" jsonschema:"files to read; each item has a path and, optionally, a line range, or a heading or a list item of a Markdown file"`
	MaxBytesPerFile int        `json:"max_bytes_per_file,omitempty" jsonschema:"content limit for each file in bytes; default 32768"`
	LineNumbers     bool       `json:"line_numbers,omitempty" jsonschema:"prefix each line with its number and a tab"`
}

type readItem struct {
	Path      string `json:"path" jsonschema:"file path"`
	StartLine int    `json:"start_line,omitempty" jsonschema:"first line to return, counted from 1"`
	EndLine   int    `json:"end_line,omitempty" jsonschema:"last line to return, included"`
	Heading   string `json:"heading,omitempty" jsonschema:"Markdown: return the whole section under this heading, up to the next heading of the same or a higher level; the title or a part that only one title has, with or without the # marks; not with a line range"`
	Item      int    `json:"item,omitempty" jsonschema:"Markdown: return the whole numbered list item with this number, with its paragraphs and sublists; with heading, the item of that section; not with a line range"`
}

// unreadOut is an item that the response had no room for.
type unreadOut struct {
	Path      string              `json:"path"`
	SizeBytes int64               `json:"size_bytes,omitempty"`
	Truncated bool                `json:"truncated"`
	Error     *contract.ItemError `json:"error"`
}

type fileOut struct {
	Path       string `json:"path"`
	SHA256     string `json:"sha256,omitempty"`
	SizeBytes  int64  `json:"size_bytes"`
	TotalLines int    `json:"total_lines"`
	StartLine  int    `json:"start_line"`
	EndLine    int    `json:"end_line"`
	Content    string `json:"content"`
	Truncated  bool   `json:"truncated"`
	// Heading is the title of the section that a read by heading found.
	Heading string `json:"heading,omitempty"`
	// NextLine is where the next read goes on, when the content was cut after a whole line.
	NextLine int                 `json:"next_line,omitempty"`
	Error    *contract.ItemError `json:"error,omitempty"`
}

const (
	// envelopeReserve is kept free for the envelope, the summary, the warnings and the errors.
	envelopeReserve = 1024
	// itemOverhead is the JSON size of an item without its content and path.
	itemOverhead = 400
	// minItemRoom is the least room worth a read; it also covers the errors of a failed item.
	minItemRoom      = 400
	defaultReadBytes = 32 << 10
	// maxHashFactor bounds the size of a file that a ranged read hashes, in multiples of MaxFileBytes.
	maxHashFactor = 64
)

func (f *server) addReadTools() {
	schema := contract.Schema[readIn](
		contract.At("items", contract.MinItems(1)),
		contract.At("items.[].start_line", contract.Range(1, 1<<30)),
		contract.At("items.[].end_line", contract.Range(1, 1<<30)),
		contract.At("items.[].heading", contract.Length(1, 300)),
		contract.At("items.[].item", contract.Range(1, 1<<20)),
		contract.At("max_bytes_per_file", contract.Range(1, float64(f.opts.MaxFileBytes))),
	)
	contract.Add(f.s, contract.Tool{
		Name:  "filesystem_read_files",
		Title: "Read files",
		Description: "Read one or more text files of the project, whole or by line range; use it instead of cat, head, tail, sed -n or awk. Use it to see a file before you change it. " +
			"For a part of a Markdown file, pass heading or item and not a guessed line range: the result is the whole section or the whole numbered list item, with its start_line and end_line. " +
			"For each file it returns the content, the sha256 of the whole file, the size, the total number of lines and the lines returned. " +
			"Pass the sha256 later as expected_sha256 when you change the file.\n\n" +
			"Paths inside .git are refused (they can hold credentials); use git-mcp. Limits: binary files return an error with their size and sha256 and no content. A file larger than the server file limit needs start_line and end_line. " +
			fmt.Sprintf("One response holds about %d KB of content for all its files, less in some agent tools, and one file at most max_bytes_per_file (32 KB by default), so read few large files per call. ", f.readBudget()>>10) +
			"An item cut there has truncated true: read on from next_line. Files that did not fit are listed with their size, and next_batch holds the items to pass in the next call. One failed item does not stop the others.",
		Effect:     contract.ReadOnly,
		Idempotent: true,
	}, schema, f.readFiles)
}

func (f *server) readFiles(ctx context.Context, c *contract.Call, in readIn) contract.Result {
	if e := f.batchLimit(len(in.Items), "items"); e != nil {
		return contract.Fail("Too many items", e)
	}
	perFile := in.MaxBytesPerFile
	if perFile == 0 {
		perFile = defaultReadBytes
	}
	budget := f.readBudget()
	// reserve[i] is the room that the items after i need if they stay unread, so a full response
	// still lists them. It takes at most half of the budget.
	reserve := make([]int, len(in.Items))
	for i := len(in.Items) - 1; i > 0; i-- {
		reserve[i-1] = min(reserve[i]+unreadCost(in.Items[i]), budget/2)
	}
	out := make([]any, 0, len(in.Items))
	var errs []*contract.Error
	var resources []string
	var unread []readItem
	cut := false
	for i, it := range in.Items {
		room := budget - reserve[i] - itemOverhead - 2*len(it.Path)
		// After the first unread item the rest stay unread too, so next_batch keeps the order asked.
		if len(unread) > 0 || room < minItemRoom || ctx.Err() != nil {
			unread = append(unread, it)
			continue
		}
		o, e := f.readOne(reading(c), it, perFile, room, in.LineNumbers)
		if e != nil {
			o = fileOut{Path: it.Path, Error: contract.AsItem(e), SizeBytes: o.SizeBytes, SHA256: o.SHA256}
			errs = append(errs, e.On(it.Path))
			budget -= jsonSize(e)
		} else {
			resources = append(resources, o.Path)
			cut = cut || o.Truncated
		}
		budget -= o.cost()
		out = append(out, o)
	}
	data := map[string]any{"semantics": contract.Independent}
	res := contract.Result{Summary: fmt.Sprintf("Read %d of %d files", len(in.Items)-len(errs)-len(unread), len(in.Items)), Resources: resources}
	if len(unread) > 0 {
		listed, next := f.listUnread(unread, perFile, budget)
		out = append(out, listed...)
		advice := "read them in another call, with fewer items per call"
		if len(next) > 0 {
			data["next_batch"] = next
			advice = "pass next_batch as items in the next call"
		}
		errs = append(errs, limited(fmt.Sprintf("%d files were not read because the response is full", len(unread)),
			fmt.Sprintf("%d bytes per response", f.s.MaxResponseBytes()), "--max-response-bytes", advice))
		if n := len(unread) - len(listed); n > 0 {
			res.Warnings = append(res.Warnings, fmt.Sprintf("%d of the files that were not read are not listed, for lack of room", n))
		}
	}
	if cut {
		res.Warnings = append(res.Warnings, "some content is truncated; read on with next_line as start_line")
	}
	data["files"] = out
	res.Data, res.Errors = data, errs
	return res
}

// readBudget is the room for the items of one read. Each item counts at the size of its JSON, so
// it can use more of the response than the other tools do.
func (f *server) readBudget() int { return f.s.MaxResponseBytes()*9/10 - envelopeReserve }

func newUnread(it readItem, size int64) unreadOut {
	return unreadOut{Path: it.Path, SizeBytes: size, Truncated: true,
		Error: &contract.ItemError{Code: contract.LimitExceeded, Message: "not read"}}
}

// unreadCost is the most room that an unread item takes, in the list and in next_batch.
func unreadCost(it readItem) int { return jsonSize(newUnread(it, 1<<31)) + jsonSize(it) + 2 }

// listUnread lists the items that were not read, with their sizes, as far as room allows, and picks
// those of them that fit together in the next call.
func (f *server) listUnread(items []readItem, perFile, room int) (listed []any, next []readItem) {
	left := f.readBudget()
	for _, it := range items {
		if room -= unreadCost(it); room < 0 {
			break
		}
		size, readable := f.sizeWithoutAsking(it.Path)
		listed = append(listed, newUnread(it, size))
		if !readable {
			continue
		}
		// The JSON of a text is about a tenth longer than the text.
		need := int(min(size, int64(perFile)))*11/10 + itemOverhead + unreadCost(it)
		if len(next) == 0 || need <= left {
			next = append(next, it)
			left -= need
		}
	}
	return listed, next
}

// sizeWithoutAsking returns the size of a file inside the roots. It never puts a question to the
// person, so a path outside gives 0. readable is false when a read would fail or ask.
func (f *server) sizeWithoutAsking(p string) (size int64, readable bool) {
	dir, rel, e := f.s.Roots.Resolve(p)
	if e != nil || hasGitComponent(rel) {
		return 0, false
	}
	l := loc{root: f.roots[dir], dir: dir, rel: cmp.Or(rel, ".")}
	st, err := l.root.Stat(l.rel)
	if err != nil || !st.Mode().IsRegular() {
		return 0, false
	}
	return st.Size(), !f.isSecret(l)
}

func (o fileOut) cost() int {
	b, _ := json.Marshal(o)
	return len(b)
}

func (f *server) readOne(ac *access, it readItem, maxBytes, jsonRoom int, numbered bool) (fileOut, *contract.Error) {
	l, e := f.locateReadable(ac, it.Path)
	if e != nil {
		return fileOut{}, e
	}
	if e := f.guardSecret(l); e != nil {
		return fileOut{}, e
	}
	if it.StartLine > 0 && it.EndLine > 0 && it.EndLine < it.StartLine {
		return fileOut{}, contract.Errorf(contract.InvalidArgument, "end_line is before start_line")
	}
	bySection := it.Heading != "" || it.Item > 0
	if bySection && (it.StartLine > 0 || it.EndLine > 0) {
		return fileOut{}, contract.Errorf(contract.InvalidArgument, "pass heading or item, or a line range, not both")
	}
	file, st, err := openRead(l)
	if st != nil && st.IsDir() {
		return fileOut{}, contract.Errorf(contract.InvalidState, "the path is a directory; use filesystem_list_directory")
	}
	if err != nil {
		return fileOut{}, fsError(err, it.Path)
	}
	defer file.Close()
	ranged := it.StartLine > 0 || it.EndLine > 0
	if st.Size() > maxHashFactor*f.opts.MaxFileBytes {
		return fileOut{}, limited(fmt.Sprintf("the file has %d bytes", st.Size()), fmt.Sprintf("%d bytes to read even a part of a file", maxHashFactor*f.opts.MaxFileBytes), "--max-file-bytes x 64", "use a search to find the lines you need in a smaller file")
	}
	if st.Size() > f.opts.MaxFileBytes && !ranged {
		return fileOut{}, limited(fmt.Sprintf("the file has %d bytes", st.Size()), f.fileLimit(), "--max-file-bytes", "pass start_line and end_line to read part of it")
	}
	sum, sample, err := hashAndSample(file)
	if err != nil {
		return fileOut{}, fsError(err, it.Path)
	}
	out := fileOut{Path: f.display(l), SizeBytes: st.Size(), SHA256: sum}
	if !looksText(sample, len(sample) == sniffBytes) {
		return out, contract.Errorf(contract.UnsupportedContent, "the file is binary or not UTF-8, so its content is not returned")
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return fileOut{}, fsError(err, it.Path)
	}
	if bySection {
		text, err := io.ReadAll(file)
		if err != nil {
			return fileOut{}, fsError(err, it.Path)
		}
		var e *contract.Error
		if it.StartLine, it.EndLine, out.Heading, e = findSection(string(text), it.Heading, it.Item); e != nil {
			return out, e
		}
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			return fileOut{}, fsError(err, it.Path)
		}
	}
	if err := fillLines(&out, file, it, maxBytes, jsonRoom, numbered); err != nil {
		return out, err
	}
	return out, nil
}

func hashAndSample(r io.Reader) (sum string, sample []byte, err error) {
	h := sha256.New()
	sample = make([]byte, sniffBytes)
	n, err := io.ReadFull(r, sample)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return "", nil, err
	}
	sample = sample[:n]
	h.Write(sample)
	if _, err := io.Copy(h, r); err != nil {
		return "", nil, err
	}
	return hex.EncodeToString(h.Sum(nil)), sample, nil
}

// fillLines counts every line and keeps the lines of the requested range up to maxBytes. With
// numbered, each kept line starts with its number and a tab, and both limits count that prefix.
func fillLines(out *fileOut, r io.Reader, it readItem, maxBytes, jsonRoom int, numbered bool) *contract.Error {
	start, end := max(it.StartLine, 1), it.EndLine
	var content strings.Builder
	sc := newLineScanner(r)
	line, partial := 0, false
	for sc.Scan() {
		line++
		if line < start || (end > 0 && line > end) {
			continue
		}
		text := sc.Text()
		if numbered && !out.Truncated {
			text = strconv.Itoa(line) + "\t" + text
		}
		if out.Truncated {
			continue
		}
		room := maxBytes - content.Len()
		enc := jsonLen(text)
		if len(text) > room || enc > jsonRoom {
			out.Truncated = true
			if content.Len() == 0 {
				part, _ := fitJSON(cutBytes(text, room), jsonRoom)
				content.WriteString(part)
				partial = true // the cut is inside the line, so no line range reads on from it
				jsonRoom -= jsonLen(part)
				out.EndLine = line
			}
			continue
		}
		content.WriteString(text)
		jsonRoom -= enc
		out.EndLine = line
	}
	if err := sc.Err(); err != nil {
		return limited("a line is longer than 4 MiB, so the file cannot be read by lines", "4 MiB per line", "", "search the file for the text you need instead of reading it")
	}
	out.TotalLines = line
	out.StartLine = start
	if out.Truncated && !partial {
		out.NextLine = out.EndLine + 1
	}
	if start > line && !(line == 0 && start == 1) {
		return contract.Errorf(contract.InvalidArgument, "start_line %d is after the last line; the file has %d lines", start, line)
	}
	out.Content = content.String()
	return nil
}
