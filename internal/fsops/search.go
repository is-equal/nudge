package fsops

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/is-equal/nudge/internal/contract"
	"github.com/is-equal/nudge/internal/pathglob"
)

type searchIn struct {
	Mode           string   `json:"mode" jsonschema:"name: file names; text: literal string in content; regex: RE2 expression in content"`
	Query          string   `json:"query" jsonschema:"name: glob or part of the name; text: the string; regex: a Go (RE2) expression"`
	Path           string   `json:"path,omitempty" jsonschema:"directory to search; default is the root"`
	Extensions     []string `json:"extensions,omitempty" jsonschema:"only files with these extensions, without the dot, for example go"`
	Glob           string   `json:"glob,omitempty" jsonschema:"only paths from the root that match, for example src/**/*.{ts,tsx}; a glob without / matches the file name at any depth, and so does each {a,b} alternative without /: write ./AGENTS.md for a file of the root"`
	ExcludeDirs    []string `json:"exclude_dirs,omitempty" jsonschema:"directory names to skip; default node_modules. .git is always skipped"`
	CaseSensitive  *bool    `json:"case_sensitive,omitempty" jsonschema:"default true"`
	OutputMode     string   `json:"output_mode,omitempty" jsonschema:"files (default): paths; count: matches per file; content: lines"`
	Context        int      `json:"context,omitempty" jsonschema:"lines around each match, 0-10; content only"`
	LineLength     int      `json:"line_length,omitempty" jsonschema:"most characters of a line to return, 20-4096; default 200; content only. Raise it for a file with long lines, such as a doc with one paragraph per line"`
	Multiline      bool     `json:"multiline,omitempty" jsonschema:"match over the whole file, so \\n and (?s) work; line and end_line give the span"`
	Sort           string   `json:"sort,omitempty" jsonschema:"path (default), or modified: newest first, with the time"`
	IncludeIgnored bool     `json:"include_ignored,omitempty" jsonschema:"also search what .gitignore ignores; default false"`
	MaxResults     int      `json:"max_results,omitempty" jsonschema:"most results to return; default 100"`
	Cursor         string   `json:"cursor,omitempty" jsonschema:"next_cursor of the previous response"`
}

// matchOut is a result of the content mode: a line, the lines of a multiline match, or a block of
// lines around matches (with context), where Matches lists the lines that matched.
type matchOut struct {
	Path     string `json:"path"`
	Line     int    `json:"line,omitempty"`
	EndLine  int    `json:"end_line,omitempty"`
	Matches  []int  `json:"matches,omitempty"`
	Text     string `json:"text,omitempty"`
	Modified string `json:"modified,omitempty"`
}

type countItem struct {
	Path     string `json:"path"`
	Count    int    `json:"count"`
	Modified string `json:"modified,omitempty"`
}

const (
	maxMatchText     = 200
	maxMultilineText = 500
)

func (f *server) addSearchTool() {
	contract.Add(f.s, contract.Tool{
		Name:  "filesystem_search",
		Title: "Search files",
		Description: "Find files by name, or by content with a literal string or a regex (Go RE2), below a directory of the project; use it instead of grep, rg or find on files. " +
			"Files ignored by git are skipped when git is available. output_mode files (default) lists paths, count gives the matches of each file and content gives the lines. A line longer than line_length (200 characters by default) is cut around its match, and … marks a cut start. " +
			"Name and text searches ignore case when case_sensitive is false.\n\n" +
			"Results come in path order, or newest first with sort modified. Binary files and files over the server file limit are skipped and counted in skipped. " +
			"Symlinked directories are not followed. When max_results cuts the list, truncated is true and next_cursor goes into the next call.",
		Effect:     contract.ReadOnly,
		Idempotent: true,
	}, contract.Schema[searchIn](
		contract.At("mode", contract.Enum("name", "text", "regex")),
		contract.At("query", contract.Length(1, 1000)),
		contract.At("output_mode", contract.Enum("files", "count", "content")),
		contract.At("context", contract.Range(0, maxContext)),
		contract.At("line_length", contract.Range(minLineLength, maxLineLength)),
		contract.At("sort", contract.Enum("path", "modified")),
		contract.At("max_results", contract.Range(1, float64(f.opts.MaxResults))),
		contract.At("extensions", contract.Items(1, 50)),
	), f.search)
}

const (
	maxContext    = 10
	minLineLength = 20
	maxLineLength = 4096
)

// matcher tests the text of one line, or of a whole file in multiline mode. A literal that every
// match must contain, lit, lets a search skip a file with bytes.Index before any regex runs.
type matcher struct {
	re  *regexp.Regexp // nil when the query is a plain literal
	lit []byte
}

func (m *matcher) line(b []byte) bool {
	if m.re == nil {
		return bytes.Contains(b, m.lit)
	}
	return m.re.Match(b)
}

func newMatcher(mode, q string, fold, multiline bool) (matcher, *contract.Error) {
	if mode == "text" {
		if !fold && !multiline {
			return matcher{lit: []byte(q)}, nil
		}
		q = regexp.QuoteMeta(q)
	}
	if fold {
		q = "(?i)" + q
	}
	re, err := regexp.Compile(q)
	if err != nil {
		return matcher{}, contract.Errorf(contract.InvalidArgument, "query is not a valid regular expression: %v", err)
	}
	prefix, complete := re.LiteralPrefix()
	m := matcher{re: re, lit: []byte(prefix)}
	if complete && !multiline {
		m.re = nil // a regex that is only a literal is a substring test
	}
	return m, nil
}

type fileResult struct {
	skipped    bool
	unreadable bool
	count      int
	items      []matchOut
}

type cand struct {
	at  loc
	mod time.Time
}

type searcher struct {
	f        *server
	in       searchIn
	mode     string // output mode, "files" for a name search
	m        matcher
	name     func(string) bool
	glob     *pathglob.Glob
	ignores  *ignores
	exts     []string
	excludes []string
	byTime   bool
	skip     int
	limit    int
	itemCap  int
	seen     int
	scanned  int
	skipped  int
	total    int
	out      []any
	mods     []string
	cutOne   bool
	tooBig   *contract.Error
	more     bool
	bad      unreadable
	secret   int // secret files that a content search left out
	secretAt func(loc) bool
	room     int
}

func (f *server) search(ctx context.Context, c *contract.Call, in searchIn) contract.Result {
	skip, e := decodeCursor(in.Cursor)
	if e != nil {
		return contract.Fail("Invalid cursor", e)
	}
	start, e := f.locateReadable(reading(c), in.Path)
	if e != nil {
		return contract.Fail("Invalid path", e)
	}
	s := &searcher{f: f, in: in, mode: or2(in.OutputMode, "files"), byTime: in.Sort == "modified", skip: skip, limit: or(in.MaxResults, 100),
		excludes: in.ExcludeDirs, out: []any{}, room: f.responseBudget() - envelopeReserve}
	s.itemCap = skip + s.limit + 1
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
	var ignoreMode, ignoreWarn string
	s.ignores, ignoreMode, ignoreWarn = f.ignoreFor(ctx, start, in.IncludeIgnored)
	cands := s.walk(ctx, start)
	s.consumeAll(ctx, cands)
	if s.tooBig != nil {
		return contract.Fail("Result too large", s.tooBig)
	}
	key := map[string]string{"files": "files", "count": "counts", "content": "matches"}[s.mode]
	data := map[string]any{key: s.out, "files_scanned": s.scanned, "truncated": s.more}
	if s.skipped > 0 {
		data["skipped"] = s.skipped
	}
	if s.mode == "count" {
		data["total"] = s.total
	}
	if ignoreMode != "" {
		data["ignore"] = ignoreMode
	}
	if s.more {
		data["next_cursor"] = encodeCursor(skip + len(s.out))
	}
	summary := fmt.Sprintf("Found %d files", len(s.out))
	if s.mode == "content" {
		summary = fmt.Sprintf("Found %d matches in %d files", len(s.out), s.outFiles())
	}
	if s.mode == "files" && s.byTime {
		data["modified"] = s.mods // the time of each file in files, in the same order
	}
	res := contract.OK(summary, data)
	res.Warnings = s.bad.warning()
	res.Warnings = append(res.Warnings, s.ignores.warning()...)
	if s.secret > 0 {
		res.Warnings = append(res.Warnings, secretsLeftOut(s.secret, "searched"))
	}
	if ignoreWarn != "" {
		res.Warnings = append(res.Warnings, ignoreWarn)
	}
	if s.cutOne {
		res.Warnings = append(res.Warnings, "a result was longer than the response budget and its text was cut")
	}
	res.Resources = []string{f.display(start)}
	return res
}

// outFiles counts the files that the page's matches come from.
func (s *searcher) outFiles() int {
	seen := map[string]bool{}
	for _, v := range s.out {
		if m, ok := v.(matchOut); ok {
			seen[m.Path] = true
		}
	}
	return len(seen)
}

func (s *searcher) caseSensitive() bool { return s.in.CaseSensitive == nil || *s.in.CaseSensitive }

func (s *searcher) compile() *contract.Error {
	in := s.in
	if g, err := pathglob.Compile(in.Glob); err != nil {
		return contract.Errorf(contract.InvalidArgument, "glob is not valid: %v", err)
	} else {
		s.glob = g
	}
	if in.Mode == "name" {
		s.mode = "files"
		return s.compileName()
	}
	switch {
	case in.Context > 0 && s.mode != "content":
		return contract.Errorf(contract.InvalidArgument, "context needs output_mode content")
	case in.Context > 0 && in.Multiline:
		return contract.Errorf(contract.InvalidArgument, "context cannot be used with multiline")
	case in.LineLength > 0 && (s.mode != "content" || in.Multiline):
		return contract.Errorf(contract.InvalidArgument, "line_length needs output_mode content, without multiline")
	}
	m, e := newMatcher(in.Mode, in.Query, !s.caseSensitive(), in.Multiline)
	s.m = m
	return e
}

func (s *searcher) compileName() *contract.Error {
	q := s.in.Query
	if strings.ContainsAny(q, "*?[") {
		if _, err := filepath.Match(q, ""); err != nil {
			return contract.Errorf(contract.InvalidArgument, "query is not a valid glob: %v", err)
		}
		if !s.caseSensitive() {
			q = strings.ToLower(q)
		}
		s.name = func(name string) bool {
			if !s.caseSensitive() {
				name = strings.ToLower(name)
			}
			ok, _ := filepath.Match(q, name)
			return ok
		}
		return nil
	}
	if !s.caseSensitive() {
		q = strings.ToLower(q)
		s.name = func(n string) bool { return strings.Contains(strings.ToLower(n), q) }
		return nil
	}
	s.name = func(n string) bool { return strings.Contains(n, q) }
	return nil
}

// walk lists the files that the search may read, in walk order or newest first, after the filters
// that need no read: excluded folders, git's ignore rules, extensions and the glob.
func (s *searcher) walk(ctx context.Context, start loc) []cand {
	var cands []cand
	s.secretAt = s.f.walkSecret(start)
	_ = fs.WalkDir(start.root.FS(), start.fsPath(), func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			s.more = true // stopped by the time limit; the call reports the timeout
			return fs.SkipAll
		}
		if err != nil {
			s.bad.add(s.f.display(loc{root: start.root, dir: start.dir, rel: filepath.FromSlash(p)}))
			return nil
		}
		if p != start.fsPath() && skipped(d, s.excludes) {
			return skipEntry(d)
		}
		if p != start.fsPath() && s.ignores.has(p, d.IsDir()) {
			return skipEntry(d)
		}
		if d.IsDir() && p != start.fsPath() {
			s.ignores.enter(ctx, start.root, p)
		}
		if d.IsDir() || !d.Type().IsRegular() || !s.extensionOK(d.Name()) || !s.glob.Match(p) {
			return nil
		}
		c := cand{at: loc{root: start.root, dir: start.dir, rel: filepath.FromSlash(p)}}
		if s.in.Mode != "name" && s.secretAt(c.at) {
			s.secret++
			return nil
		}
		if s.byTime {
			info, err := d.Info()
			if err != nil {
				s.bad.add(s.f.display(c.at))
				return nil
			}
			c.mod = info.ModTime()
		}
		cands = append(cands, c)
		return nil
	})
	if s.byTime {
		slices.SortStableFunc(cands, func(a, b cand) int { return b.mod.Compare(a.mod) })
	}
	return cands
}

func (s *searcher) extensionOK(name string) bool {
	if len(s.exts) == 0 {
		return true
	}
	return slices.Contains(s.exts, strings.ToLower(strings.TrimPrefix(filepath.Ext(name), ".")))
}

func (s *searcher) stamp(c cand) string {
	if !s.byTime {
		return ""
	}
	return c.mod.UTC().Format(time.RFC3339)
}

// add counts a result and keeps it when it falls in the requested page. It reports whether the
// result was kept. A page always holds at least one result: a result that alone is over the budget
// is cut to fit, so a cursor never points at the same place twice.
func (s *searcher) add(v any, extra ...int) bool {
	if s.more {
		return false
	}
	if s.seen < s.skip {
		s.seen++
		return false
	}
	if len(s.out) == s.limit {
		s.more = true
		return false
	}
	size := jsonSize(v) + 1
	for _, x := range extra {
		size += x // what goes beside the result in the response, such as its time
	}
	if size > s.room {
		m, ok := v.(matchOut)
		if len(s.out) > 0 {
			s.more = true
			return false
		}
		if !ok {
			s.tooBig = tooLarge(s.f, "a single result")
			s.more = true
			return false
		}
		bare := m
		bare.Text = ""
		m.Text, _ = fitJSON(m.Text, max(s.room-jsonSize(bare)-1, 0))
		s.cutOne = true
		v, size = m, jsonSize(m)+1
	}
	s.room -= size
	s.out = append(s.out, v)
	if c, ok := v.(countItem); ok {
		s.total += c.Count
	}
	return true
}

// consumeAll feeds the results of the files to the page, in the order of the list. A name search
// reads nothing. A content search reads the files with a pool of workers; the collector takes their
// results in order, so the output and the cursor never depend on which worker was faster. It stops
// at the end of the page, and the workers stop with it.
func (s *searcher) consumeAll(ctx context.Context, cands []cand) {
	if s.in.Mode == "name" {
		for _, c := range cands {
			if s.more || ctx.Err() != nil {
				s.more = s.more || ctx.Err() != nil
				return
			}
			s.scanned++
			if s.name(filepath.Base(c.at.rel)) {
				s.addFile(c)
			}
		}
		return
	}
	if len(cands) == 0 || s.more {
		return
	}
	spans := folderSpans(cands)
	workers := min(runtime.GOMAXPROCS(0), len(spans))
	window := 4 * workers
	cctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer wg.Wait()
	defer cancel()
	type indexed struct {
		i    int
		last bool // the last file of its span
		r    fileResult
	}
	sem := make(chan struct{}, window)
	jobs := make(chan [2]int)
	results := make(chan indexed, window*maxSpan) // never full: at most window spans are unread
	wg.Add(1 + workers)
	go func() {
		defer wg.Done()
		defer close(jobs)
		for _, sp := range spans {
			select {
			case sem <- struct{}{}:
			case <-cctx.Done():
				return
			}
			select {
			case jobs <- sp:
			case <-cctx.Done():
				return
			}
		}
	}()
	for w := 0; w < workers; w++ {
		go func() {
			defer wg.Done()
			var buf []byte
			for sp := range jobs {
				root, closeRoot := folderRoot(cands[sp[0]].at)
				for i := sp[0]; i < sp[1]; i++ {
					name := cands[i].at.rel
					if root != cands[i].at.root {
						name = filepath.Base(name)
					}
					results <- indexed{i, i == sp[1]-1, s.scanFile(cctx, cands[i], root, name, &buf)}
				}
				closeRoot()
			}
		}()
	}
	pending := map[int]indexed{}
	for next := 0; next < len(cands) && !s.more; {
		if ctx.Err() != nil {
			s.more = true
			return
		}
		r, ok := pending[next]
		if !ok {
			select {
			case x := <-results:
				pending[x.i] = x
			case <-ctx.Done():
			}
			continue
		}
		delete(pending, next)
		s.consume(cands[next], r.r)
		if r.last {
			<-sem
		}
		next++
	}
}

func (s *searcher) addFile(c cand) {
	extra := 0
	if s.byTime {
		extra = len(time.RFC3339) + 3 // the time in the parallel list: quotes, comma and a zone
	}
	if s.add(s.f.display(c.at), extra) && s.byTime {
		s.mods = append(s.mods, s.stamp(c))
	}
}

func (s *searcher) consume(c cand, r fileResult) {
	if r.skipped {
		s.skipped++
		if r.unreadable {
			s.bad.add(s.f.display(c.at))
		}
		return
	}
	s.scanned++
	switch {
	case r.count == 0:
	case s.mode == "files":
		s.addFile(c)
	case s.mode == "count":
		s.add(countItem{Path: s.f.display(c.at), Count: r.count, Modified: s.stamp(c)})
	default:
		stamp := s.stamp(c)
		shown := s.f.display(c.at)
		for _, it := range r.items {
			it.Path, it.Modified = shown, stamp
			s.add(it)
		}
	}
}

// scanFile reads a file once and matches on the whole buffer.
func (s *searcher) scanFile(ctx context.Context, c cand, root *os.Root, name string, buf *[]byte) fileResult {
	if ctx.Err() != nil {
		return fileResult{skipped: true}
	}
	file, st, err := openIn(root, name)
	if err != nil {
		return fileResult{skipped: true, unreadable: !isNotRegular(err)}
	}
	defer file.Close()
	if st.Size() > s.f.opts.MaxFileBytes {
		return fileResult{skipped: true}
	}
	size := int(st.Size())
	if cap(*buf) < size {
		*buf = make([]byte, size+size/4)
	}
	b := (*buf)[:size]
	n, err := io.ReadFull(file, b)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return fileResult{skipped: true, unreadable: true}
	}
	b = b[:n]
	if !looksText(b[:min(n, sniffBytes)], n >= sniffBytes) {
		return fileResult{skipped: true}
	}
	if s.in.Multiline && bytes.Contains(b, []byte("\r\n")) {
		b = dropCRBeforeNewline(b) // so $ and the match text behave as in line mode
	}
	if len(s.m.lit) > 0 && bytes.Index(b, s.m.lit) < 0 {
		return fileResult{}
	}
	if s.in.Multiline {
		return s.scanMultiline(b)
	}
	return s.scanLines(b)
}

// maxSpan is the most files that one worker takes at once.
const maxSpan = 32

// folderSpans cuts the list into runs of consecutive files of one folder, so a worker opens the
// folder once and then each file by its name, which is one open for each file and not one for each
// level of its path. A run is also the unit of work that the pool hands out.
func folderSpans(cands []cand) [][2]int {
	var spans [][2]int
	for lo := 0; lo < len(cands); {
		dir := filepath.Dir(cands[lo].at.rel)
		hi := lo + 1
		for hi < len(cands) && hi-lo < maxSpan && filepath.Dir(cands[hi].at.rel) == dir {
			hi++
		}
		spans = append(spans, [2]int{lo, hi})
		lo = hi
	}
	return spans
}

// folderRoot opens the folder of a file as a root, so that its files open with one step. When the
// folder cannot be opened that way it returns the root of the file, and the file opens as before.
func folderRoot(at loc) (root *os.Root, closeRoot func()) {
	dir := filepath.Dir(at.rel)
	if dir == "." {
		return at.root, func() {}
	}
	sub, err := at.root.OpenRoot(dir)
	if err != nil {
		return at.root, func() {}
	}
	return sub, func() { sub.Close() }
}

func isNotRegular(err error) bool { return err == errNotRegular }

var newline = []byte{'\n'}

// dropCRBeforeNewline removes the \r of each \r\n in place. Line numbers do not change.
func dropCRBeforeNewline(b []byte) []byte {
	w := 0
	for i := 0; i < len(b); i++ {
		if b[i] == '\r' && i+1 < len(b) && b[i+1] == '\n' {
			continue
		}
		b[w] = b[i]
		w++
	}
	return b[:w]
}

// eachLine calls fn for every line of b that matches, with its number and its bounds (without the
// newline). When the query has a literal it jumps from one occurrence to the next, so lines that
// cannot match are never looked at. fn returns false to stop.
func (m *matcher) eachLine(b []byte, fn func(no, ls, le int) bool) {
	no, counted, next := 1, 0, 0
	for next <= len(b) {
		ls := next
		if len(m.lit) > 0 {
			i := bytes.Index(b[next:], m.lit)
			if i < 0 {
				return
			}
			ls = bytes.LastIndexByte(b[:next+i], '\n') + 1
		} else if ls >= len(b) {
			return
		}
		le := len(b)
		if i := bytes.IndexByte(b[ls:], '\n'); i >= 0 {
			le = ls + i
		}
		next = le + 1
		if m.line(bytes.TrimRight(b[ls:le], "\r")) {
			no += bytes.Count(b[counted:ls], newline)
			counted = ls
			if !fn(no, ls, le) {
				return
			}
		}
	}
}

// first returns where the first match of a line starts, or -1.
func (m *matcher) first(b []byte) int {
	if m.re == nil {
		return bytes.Index(b, m.lit)
	}
	if loc := m.re.FindIndex(b); loc != nil {
		return loc[0]
	}
	return -1
}

// cutLine shortens a line to the line length of the search. A line that is too long is cut
// around its first match, a quarter of the room before it, so the match and what follows are in
// the result; a line cut from its start would often leave the match out. An ellipsis marks a
// start that was cut.
func (s *searcher) cutLine(line []byte) string {
	n := maxMatchText
	if s.in.LineLength > 0 {
		n = s.in.LineLength
	}
	line = bytes.TrimRight(line, "\r")
	text := string(line)
	if utf8.RuneCountInString(text) <= n {
		return text
	}
	runes := []rune(text)
	start := 0
	if at := s.m.first(line); at > 0 {
		start = max(0, min(utf8.RuneCount(line[:at])-n/4, len(runes)-n))
	}
	if start == 0 {
		return string(runes[:n])
	}
	return "…" + string(runes[start+1:start+n])
}

func (s *searcher) scanLines(b []byte) fileResult {
	var r fileResult
	switch s.mode {
	case "files":
		s.m.eachLine(b, func(int, int, int) bool { r.count = 1; return false })
	case "count":
		s.m.eachLine(b, func(int, int, int) bool { r.count++; return true })
	case "content":
		if s.in.Context > 0 {
			return s.scanContext(b)
		}
		s.m.eachLine(b, func(no, ls, le int) bool {
			r.count++
			r.items = append(r.items, matchOut{Line: no, Text: s.cutLine(b[ls:le])})
			return len(r.items) < s.itemCap
		})
	}
	return r
}

// maxBlockLines caps a block, so that a file where every line matches gives blocks that fit in a
// page and not one block of the whole file.
const maxBlockLines = 60

// block is a run of lines around one or more matches, from line from up to the context after the
// last match.
type block struct {
	from, fromOff int
	last, lastEnd int // the last match: its line and where its line ends
	matches       []int
}

// lineBack goes k lines up from the start of line no at off, or to the start of the file.
func lineBack(b []byte, off, no, k int) (int, int) {
	for ; k > 0 && off > 0; k-- {
		off = bytes.LastIndexByte(b[:off-1], '\n') + 1
		no--
	}
	return off, no
}

// lineForward goes k lines down from the end of line no at off, or to the end of the file.
func lineForward(b []byte, off, no, k int) (int, int) {
	for ; k > 0 && off+1 < len(b); k-- {
		off++
		if i := bytes.IndexByte(b[off:], '\n'); i >= 0 {
			off += i
		} else {
			off = len(b)
		}
		no++
	}
	return off, no
}

func (s *searcher) scanContext(b []byte) fileResult {
	var r fileResult
	var cur *block
	n, prevTo := s.in.Context, 0
	flush := func(to int) {
		end, endNo := lineForward(b, cur.lastEnd, cur.last, to-cur.last)
		lines := bytes.Split(b[cur.fromOff:end], newline)
		for i, l := range lines {
			lines[i] = []byte(s.cutLine(l))
		}
		r.items = append(r.items, matchOut{Line: cur.from, EndLine: endNo, Matches: cur.matches, Text: string(bytes.Join(lines, newline))})
		prevTo = endNo
	}
	s.m.eachLine(b, func(no, ls, le int) bool {
		r.count++
		if cur != nil {
			if no-n <= cur.last+n+1 && no+n-cur.from+1 <= maxBlockLines {
				cur.last, cur.lastEnd = no, le
				cur.matches = append(cur.matches, no)
				return true
			}
			flush(min(cur.last+n, no-1))
			cur = nil
			if len(r.items) >= s.itemCap {
				return false
			}
		}
		off, from := lineBack(b, ls, no, min(n, no-prevTo-1))
		cur = &block{from: from, fromOff: off, last: no, lastEnd: le, matches: []int{no}}
		return true
	})
	if cur != nil && len(r.items) < s.itemCap {
		flush(cur.last + n)
	}
	return r
}

// scanMultiline runs the regex over the whole file and reports the first and last line of each
// match, with the matched text cut.
func (s *searcher) scanMultiline(b []byte) fileResult {
	var r fileResult
	n := -1
	switch s.mode {
	case "files":
		n = 1
	case "content":
		n = s.itemCap
	}
	locs := s.m.re.FindAllIndex(b, n)
	r.count = len(locs)
	if s.mode != "content" {
		return r
	}
	no, at := 1, 0
	for _, l := range locs {
		no += bytes.Count(b[at:l[0]], newline)
		at = l[0]
		end := no
		if l[1] > l[0] {
			end += bytes.Count(b[l[0]:l[1]-1], newline)
		}
		r.items = append(r.items, matchOut{Line: no, EndLine: end, Text: cutRunes(string(b[l[0]:l[1]]), maxMultilineText)})
	}
	return r
}

// tooLarge is the error of a page that cannot hold even one entry, which would otherwise return no
// entry and a cursor that does not move.
func tooLarge(f *server, what string) *contract.Error {
	return contract.Errorf(contract.ResponseTooLarge, "%s is larger than the response budget; the limit is %d bytes per response (set with --max-response-bytes); search or list a narrower path",
		what, f.s.MaxResponseBytes())
}
