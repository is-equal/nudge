package fsops

import (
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
	Items           []readItem `json:"items" jsonschema:"files to read; each item has a path and an optional line range"`
	MaxBytesPerFile int        `json:"max_bytes_per_file,omitempty" jsonschema:"content limit for each file in bytes; default 32768"`
	LineNumbers     bool       `json:"line_numbers,omitempty" jsonschema:"prefix each line with its number and a tab"`
}

type readItem struct {
	Path      string `json:"path" jsonschema:"file path"`
	StartLine int    `json:"start_line,omitempty" jsonschema:"first line to return, counted from 1"`
	EndLine   int    `json:"end_line,omitempty" jsonschema:"last line to return, included"`
}

type fileOut struct {
	Path       string              `json:"path"`
	SHA256     string              `json:"sha256,omitempty"`
	SizeBytes  int64               `json:"size_bytes"`
	TotalLines int                 `json:"total_lines"`
	StartLine  int                 `json:"start_line"`
	EndLine    int                 `json:"end_line"`
	Content    string              `json:"content"`
	Truncated  bool                `json:"truncated"`
	Error      *contract.ItemError `json:"error,omitempty"`
}

const (
	// envelopeReserve is kept free for the envelope, the summary, the warnings and the errors.
	envelopeReserve = 1024
	// itemOverhead is the JSON size of an item without its content and path.
	itemOverhead     = 400
	minItemRoom      = 64
	defaultReadBytes = 32 << 10
	// maxHashFactor bounds the size of a file that a ranged read hashes, in multiples of MaxFileBytes.
	maxHashFactor = 64
)

func (f *server) addReadTools() {
	schema := contract.Schema[readIn](
		contract.At("items", contract.MinItems(1)),
		contract.At("items.[].start_line", contract.Range(1, 1<<30)),
		contract.At("items.[].end_line", contract.Range(1, 1<<30)),
		contract.At("max_bytes_per_file", contract.Range(1, float64(f.opts.MaxFileBytes))),
	)
	contract.Add(f.s, contract.Tool{
		Name:  "filesystem_read_files",
		Title: "Read files",
		Description: "Read one or more text files of the project, whole or by line range; use it instead of cat, head, tail or sed -n. Use it to see a file before you change it. " +
			"For each file it returns the content, the sha256 of the whole file, the size, the total number of lines and the lines returned. " +
			"Pass the sha256 later as expected_sha256 when you change the file.\n\n" +
			"Paths inside .git are refused (they can hold credentials); use git-mcp. Limits: binary files return an error with their size and sha256 and no content. A file larger than the server file limit needs start_line and end_line. " +
			"When the content or the response is too long, the item has truncated true: read the next line range. One failed item does not stop the others.",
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
	budget := f.responseBudget() - envelopeReserve
	out := make([]fileOut, len(in.Items))
	var errs []*contract.Error
	var resources []string
	skipped := 0
	for i, it := range in.Items {
		out[i].Path = it.Path
		room := budget - itemOverhead - 2*len(it.Path)
		if room < minItemRoom || ctx.Err() != nil {
			e := limited("the response is full before this item", fmt.Sprintf("%d bytes per response", f.s.MaxResponseBytes()), "--max-response-bytes", "read this item in another call, with fewer items per call")
			out[i].Truncated, out[i].Error = true, contract.AsItem(e)
			errs = append(errs, e.On(it.Path))
			skipped++
			continue
		}
		o, e := f.readOne(reading(c), it, perFile, room, in.LineNumbers)
		if e != nil {
			o = fileOut{Path: it.Path, Error: contract.AsItem(e), SizeBytes: o.SizeBytes, SHA256: o.SHA256}
			errs = append(errs, e.On(it.Path))
			budget -= jsonSize(errs[len(errs)-1])
		} else {
			resources = append(resources, o.Path)
		}
		budget -= o.cost()
		out[i] = o
	}
	res := contract.Result{Data: map[string]any{"semantics": contract.Independent, "files": out}, Errors: errs, Resources: resources}
	res.Summary = fmt.Sprintf("Read %d of %d files", len(in.Items)-len(errs), len(in.Items))
	if skipped > 0 {
		res.Warnings = append(res.Warnings, fmt.Sprintf("%d files were not read because the response budget was used up; read them again in a smaller batch", skipped))
	}
	for _, o := range out {
		if o.Truncated && o.Error == nil && o.Content != "" {
			res.Warnings = append(res.Warnings, "some content is truncated; read the next line range to get the rest")
			break
		}
	}
	return res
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
	line := 0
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
	if start > line && !(line == 0 && start == 1) {
		return contract.Errorf(contract.InvalidArgument, "start_line %d is after the last line; the file has %d lines", start, line)
	}
	out.Content = content.String()
	return nil
}
