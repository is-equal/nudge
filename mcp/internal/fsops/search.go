package fsops

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/is-equal/nudge/mcp/internal/contract"
)

type searchIn struct {
	Mode          string   `json:"mode" jsonschema:"name searches file names; text searches file content for a literal string; regex searches content with a regular expression"`
	Query         string   `json:"query" jsonschema:"name: a glob or a part of the file name; text: the string; regex: a Go (RE2) expression"`
	Path          string   `json:"path,omitempty" jsonschema:"directory to search; default is the root"`
	Extensions    []string `json:"extensions,omitempty" jsonschema:"only files with these extensions, without the dot, for example go"`
	ExcludeDirs   []string `json:"exclude_dirs,omitempty" jsonschema:"directory names to skip; default node_modules. .git is always skipped"`
	CaseSensitive *bool    `json:"case_sensitive,omitempty" jsonschema:"default true"`
	MaxResults    int      `json:"max_results,omitempty" jsonschema:"most matches to return; default 100"`
	Cursor        string   `json:"cursor,omitempty" jsonschema:"next_cursor of the previous response"`
}

type matchOut struct {
	Path string `json:"path"`
	Line int    `json:"line,omitempty"`
	Text string `json:"text,omitempty"`
}

const maxMatchText = 200

func (f *server) addSearchTool() {
	contract.Add(f.s, contract.Tool{
		Name:  "filesystem_search",
		Title: "Search files",
		Description: "Find files by name or find lines by content, below a directory. Use mode name for file names, text for a literal string and regex for a regular expression (Go RE2 syntax). " +
			"Name and text searches ignore case when case_sensitive is false. Content matches return the path, the line number and the line cut to 200 characters.\n\n" +
			"Results come in a stable sorted order. Binary files and files over the server file limit are skipped and counted in skipped. " +
			"Symlinked directories are not followed. When max_results cuts the list, truncated is true and next_cursor goes into the next call.",
		Effect:     contract.ReadOnly,
		Idempotent: true,
	}, contract.Schema[searchIn](
		contract.At("mode", contract.Enum("name", "text", "regex")),
		contract.At("query", contract.Length(1, 1000)),
		contract.At("max_results", contract.Range(1, float64(f.opts.MaxResults))),
		contract.At("extensions", contract.Items(1, 50)),
	), f.search)
}

type searcher struct {
	f        *server
	in       searchIn
	match    func(string) bool
	exts     []string
	excludes []string
	skip     int
	limit    int
	seen     int
	scanned  int
	skipped  int
	out      []matchOut
	more     bool
	bad      unreadable
	room     int
}

func (f *server) search(ctx context.Context, c *contract.Call, in searchIn) contract.Result {
	skip, e := decodeCursor(in.Cursor)
	if e != nil {
		return contract.Fail("Invalid cursor", e)
	}
	start, e := f.locateReadable(in.Path)
	if e != nil {
		return contract.Fail("Invalid path", e)
	}
	s := &searcher{f: f, in: in, skip: skip, limit: or(in.MaxResults, 100), excludes: in.ExcludeDirs, out: []matchOut{}, room: f.responseBudget() - envelopeReserve}
	if s.excludes == nil {
		s.excludes = defaultExcludes
	}
	for _, x := range in.Extensions {
		s.exts = append(s.exts, strings.ToLower(strings.TrimPrefix(x, ".")))
	}
	if e := s.compile(); e != nil {
		return contract.Fail("Invalid query", e)
	}
	if st, err := start.root.Stat(start.rel); err != nil {
		return contract.Fail("Cannot search", fsError(err, in.Path))
	} else if !st.IsDir() {
		return contract.Fail("Cannot search", contract.Errorf(contract.InvalidState, "the path is not a directory").On(in.Path))
	}
	s.walk(ctx, start)
	data := map[string]any{"matches": s.out, "files_scanned": s.scanned, "skipped": s.skipped, "truncated": s.more}
	if s.more {
		data["next_cursor"] = encodeCursor(skip + len(s.out))
	}
	res := contract.OK(fmt.Sprintf("Found %d matches in %d files", len(s.out), s.scanned), data)
	res.Warnings = s.bad.warning()
	res.Resources = []string{f.display(start)}
	return res
}

func (s *searcher) caseSensitive() bool { return s.in.CaseSensitive == nil || *s.in.CaseSensitive }

func (s *searcher) compile() *contract.Error {
	q := s.in.Query
	switch s.in.Mode {
	case "regex":
		if !s.caseSensitive() {
			q = "(?i)" + q
		}
		re, err := regexp.Compile(q)
		if err != nil {
			return contract.Errorf(contract.InvalidArgument, "query is not a valid regular expression: %v", err)
		}
		s.match = re.MatchString
	case "text":
		s.match = s.substring(q)
	default:
		if strings.ContainsAny(q, "*?[") {
			return s.globMatcher(q)
		}
		s.match = s.substring(q)
	}
	return nil
}

func (s *searcher) globMatcher(q string) *contract.Error {
	if _, err := path.Match(q, ""); err != nil {
		return contract.Errorf(contract.InvalidArgument, "query is not a valid glob: %v", err)
	}
	if !s.caseSensitive() {
		q = strings.ToLower(q)
	}
	s.match = func(name string) bool {
		if !s.caseSensitive() {
			name = strings.ToLower(name)
		}
		ok, _ := path.Match(q, name)
		return ok
	}
	return nil
}

func (s *searcher) substring(q string) func(string) bool {
	if s.caseSensitive() {
		return func(t string) bool { return strings.Contains(t, q) }
	}
	q = strings.ToLower(q)
	return func(t string) bool { return strings.Contains(strings.ToLower(t), q) }
}

func (s *searcher) walk(ctx context.Context, start loc) {
	_ = fs.WalkDir(start.root.FS(), start.fsPath(), func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			s.more = true // stopped by the time limit; the call reports the timeout
			return fs.SkipAll
		}
		if s.more {
			return fs.SkipAll
		}
		if err != nil {
			s.bad.add(s.f.display(loc{root: start.root, dir: start.dir, rel: filepath.FromSlash(p)}))
			return nil
		}
		if p != start.fsPath() && skipped(d, s.excludes) {
			return skipEntry(d)
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() || !s.extensionOK(d.Name()) {
			return nil
		}
		at := loc{root: start.root, dir: start.dir, rel: filepath.FromSlash(p)}
		if s.in.Mode == "name" {
			s.scanned++
			s.add(matchOut{Path: s.f.display(at)}, s.match(d.Name()))
		} else {
			s.scanFile(at)
		}
		return nil
	})
}

func (s *searcher) extensionOK(name string) bool {
	if len(s.exts) == 0 {
		return true
	}
	return slices.Contains(s.exts, strings.ToLower(strings.TrimPrefix(filepath.Ext(name), ".")))
}

// add counts a match and keeps it when it falls in the requested page.
func (s *searcher) add(m matchOut, matched bool) {
	if !matched || s.more {
		return
	}
	if s.seen < s.skip {
		s.seen++
		return
	}
	size := jsonSize(m) + 1
	if len(s.out) == s.limit || size > s.room {
		s.more = true
		return
	}
	s.room -= size
	s.out = append(s.out, m)
}

func (s *searcher) scanFile(at loc) {
	file, st, err := openRead(at)
	if err != nil {
		s.skipped++
		if !errors.Is(err, errNotRegular) {
			s.bad.add(s.f.display(at))
		}
		return
	}
	defer file.Close()
	if st.Size() > s.f.opts.MaxFileBytes {
		s.skipped++
		return
	}
	sample := make([]byte, sniffBytes)
	n, _ := io.ReadFull(file, sample)
	if !looksText(sample[:n], n == sniffBytes) {
		s.skipped++
		return
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		s.skipped++
		return
	}
	s.scanned++
	shown := s.f.display(at)
	sc := newLineScanner(file)
	for line := 1; sc.Scan() && !s.more; line++ {
		text := strings.TrimRight(sc.Text(), "\r\n")
		if s.match(text) {
			s.add(matchOut{Path: shown, Line: line, Text: cutRunes(text, maxMatchText)}, true)
		}
	}
}
