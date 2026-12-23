package gitops

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"

	"github.com/is-equal/nudge/internal/contract"
	"github.com/is-equal/nudge/internal/secretfiles"
)

type searchHistoryIn struct {
	target
	Query         string   `json:"query" jsonschema:"text to find in one line of a change or of a commit message; an RE2 expression with regex true"`
	Regex         bool     `json:"regex,omitempty" jsonschema:"read query as a Go (RE2) regular expression, matched line by line; default false"`
	CaseSensitive *bool    `json:"case_sensitive,omitempty" jsonschema:"default true"`
	Paths         []string `json:"paths,omitempty" jsonschema:"only commits and changes of these paths, relative to the repository top level"`
	Revision      string   `json:"revision,omitempty" jsonschema:"branch, tag, sha or range such as origin/main..HEAD; default HEAD"`
	All           bool     `json:"all,omitempty" jsonschema:"search every branch and tag, and HEAD, instead of one revision"`
	Change        string   `json:"change,omitempty" jsonschema:"added (default): lines that a commit added; removed; or both"`
	Limit         int      `json:"limit,omitempty" jsonschema:"most commits with a match to return; default 50"`
	Skip          int      `json:"skip,omitempty" jsonschema:"commits to skip, for paging: next_skip of the previous answer"`
}

const (
	searchFormat = "%x1e%H%x00%h%x00%an <%ae>%x00%aI%x00%s%x00%B%x00"
	// maxSearchLine is how much of one line is searched; a longer line is counted and said.
	maxSearchLine     = 1 << 20
	maxShownLines     = 20
	maxFilesPerCommit = 100
	maxSecretsShown   = 20
	maxBinariesShown  = 10
)

type fileHit struct {
	Path   string `json:"path"`
	Change string `json:"change"`
	Lines  []int  `json:"lines"`
	Count  int    `json:"count"`
}

type commitHit struct {
	SHA          string    `json:"sha"`
	Short        string    `json:"short"`
	Author       string    `json:"author"`
	Date         string    `json:"date"`
	Subject      string    `json:"subject,omitempty"`
	InMessage    bool      `json:"in_message,omitempty"`
	Files        []fileHit `json:"files"`
	FilesOmitted int       `json:"files_omitted,omitempty"`
}

// secretSeen is a secret file that a commit added or changed. SHA is the newest such commit that
// the call scanned.
type secretSeen struct {
	Path    string `json:"path"`
	SHA     string `json:"sha"`
	Commits int    `json:"commits"`
}

// historySearch reads the output of git log -p -U0 as a stream and keeps the matches. A commit is
// taken into the result only when all of it was read, so the answer always ends between two commits.
type historySearch struct {
	match          func([]byte) bool
	added, removed bool
	secret         func(string) bool
	limit, room    int

	hits     []commitHit
	scanned  int
	more     bool // stopped at the limit or at the response budget
	secrets  []*secretSeen
	secretAt map[string]*secretSeen
	binaries int
	binary   []string
	cut      int

	cur *pendingCommit
}

// pendingCommit is the commit being read, with what it adds to the totals.
type pendingCommit struct {
	hit      commitHit
	secrets  []string
	binaries []string
	cut      int
}

func (h *historySearch) finish() (stop bool) {
	c := h.cur
	h.cur = nil
	if c == nil {
		return false
	}
	if c.hit.InMessage || len(c.hit.Files) > 0 {
		c.hit.Files = orEmpty(c.hit.Files)
		size := jsonBytes(c.hit)
		// A single commit over the budget is cut, so a page always makes progress.
		for size > h.room && len(h.hits) == 0 && len(c.hit.Files) > 1 {
			keep := len(c.hit.Files) / 2
			c.hit.FilesOmitted += len(c.hit.Files) - keep
			c.hit.Files = c.hit.Files[:keep]
			size = jsonBytes(c.hit)
		}
		if size > h.room && len(h.hits) > 0 {
			h.more = true
			return true
		}
		h.room -= size
		h.hits = append(h.hits, c.hit)
	}
	h.scanned++
	h.cut += c.cut
	h.binaries += len(c.binaries)
	for _, p := range c.binaries {
		if len(h.binary) < maxBinariesShown {
			h.binary = append(h.binary, p)
		}
	}
	for _, p := range c.secrets {
		if s := h.secretAt[p]; s != nil {
			s.Commits++
			continue
		}
		s := &secretSeen{Path: p, SHA: c.hit.SHA, Commits: 1}
		h.secretAt[p] = s
		h.secrets = append(h.secrets, s)
	}
	return false
}

func jsonBytes(v any) int {
	b, _ := json.Marshal(v)
	return len(b) + 1
}

// read consumes the stream until its end or until the page is full. The last commit stays pending:
// only the caller knows whether git ended well, and so whether that commit is whole.
func (h *historySearch) read(r io.Reader) error {
	br := bufio.NewReaderSize(r, 64<<10)
	var file diffFile
	var hunk hunkState
	for {
		first, err := br.Peek(1)
		if err != nil {
			return endOfStream(err)
		}
		if first[0] == 0x1e && !hunk.open() {
			if h.finish() {
				return nil
			}
			if len(h.hits) >= h.limit {
				h.more = true
				return nil
			}
			if err := h.header(br); err != nil {
				return endOfStream(err)
			}
			file = diffFile{}
			continue
		}
		line, cut, err := readLine(br)
		if err != nil {
			return endOfStream(err)
		}
		if h.cur == nil {
			continue
		}
		switch {
		case hunk.open():
			if len(line) > 0 && line[0] == '\\' {
				continue // "\ No newline at end of file"
			}
			h.change(&file, &hunk, line, cut)
		case bytes.HasPrefix(line, []byte("@@")):
			hunk = parseHunk(string(line))
		case bytes.HasPrefix(line, []byte("diff --")):
			file = diffFile{path: diffPath(string(line))}
			file.secret = h.secret(file.path)
			if file.secret {
				h.cur.secrets = append(h.cur.secrets, file.path)
			}
		case bytes.HasPrefix(line, []byte("deleted file mode ")) && file.secret:
			h.cur.secrets = h.cur.secrets[:len(h.cur.secrets)-1] // its removal commits no content
		case bytes.HasPrefix(line, []byte("Binary files ")) && !file.secret:
			h.cur.binaries = append(h.cur.binaries, file.path)
		}
	}
}

func endOfStream(err error) error {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return nil
	}
	return err
}

// header reads the fields of searchFormat, which end with NUL.
func (h *historySearch) header(br *bufio.Reader) error {
	var f [6]string
	for i := range f {
		raw, err := br.ReadBytes(0)
		if err != nil {
			return err
		}
		f[i] = string(raw[:len(raw)-1])
	}
	c := &pendingCommit{hit: commitHit{SHA: strings.TrimPrefix(f[0], "\x1e"), Short: f[1], Author: clip(f[2], 200), Date: f[3]}}
	for _, line := range strings.Split(f[5], "\n") {
		if h.match([]byte(strings.TrimSuffix(line, "\r"))) {
			c.hit.InMessage = true
			break
		}
	}
	// The subject is part of the message, so it stays out when the message matches: the answer
	// never repeats the text that was searched for.
	if !c.hit.InMessage {
		c.hit.Subject = clip(f[4], 200)
	}
	h.cur = c
	return nil
}

type diffFile struct {
	path   string
	secret bool
	hits   map[string]int // the index in the commit's files, by kind of change
}

// change reads one line of a hunk. In the combined diff of a merge a line has one column for each
// parent; it counts as added, or removed, only when it is so against every parent, because else it
// came from one of them and that parent's own commit has it.
func (h *historySearch) change(f *diffFile, k *hunkState, line []byte, cut bool) {
	n := len(k.old)
	if len(line) < n {
		k.close() // not a line of a hunk; the counts were wrong, so read on as headers
		return
	}
	mark, text := line[:n], line[n:]
	at, kind := 0, ""
	if bytes.IndexByte(mark, '-') >= 0 {
		if bytes.Count(mark, []byte{'-'}) == n && h.removed {
			at, kind = k.oldLine[0], "removed"
		}
		for i, m := range mark {
			if m == '-' {
				k.old[i]--
				k.oldLine[i]++
			}
		}
	} else {
		if bytes.Count(mark, []byte{'+'}) == n && h.added {
			at, kind = k.newLine, "added"
		}
		for i, m := range mark {
			if m == ' ' {
				k.old[i]--
				k.oldLine[i]++
			}
		}
		k.new--
		k.newLine++
	}
	if kind == "" || f.secret {
		return
	}
	if cut {
		h.cur.cut++
	}
	if !h.match(bytes.TrimSuffix(text, []byte{'\r'})) {
		return
	}
	i, seen := f.hits[kind]
	if !seen {
		if len(h.cur.hit.Files) == maxFilesPerCommit {
			h.cur.hit.FilesOmitted++
			i = -1
		} else {
			i = len(h.cur.hit.Files)
			h.cur.hit.Files = append(h.cur.hit.Files, fileHit{Path: f.path, Change: kind, Lines: []int{}})
		}
		if f.hits == nil {
			f.hits = map[string]int{}
		}
		f.hits[kind] = i
	}
	if i < 0 {
		return
	}
	hit := &h.cur.hit.Files[i]
	hit.Count++
	if len(hit.Lines) < maxShownLines {
		hit.Lines = append(hit.Lines, at)
	}
}

// hunkState holds the lines that a hunk still has, for each parent and for the result, so a
// content line such as "--- x" or "diff --git" is never read as a header.
type hunkState struct {
	old, oldLine []int
	new, newLine int
}

func (k *hunkState) close() { *k = hunkState{} }

func (k *hunkState) open() bool {
	if k.new > 0 {
		return true
	}
	for _, n := range k.old {
		if n > 0 {
			return true
		}
	}
	return false
}

// parseHunk reads "@@ -1,2 +3 @@" and the combined form "@@@ -1,2 -1 +3,4 @@@".
func parseHunk(line string) hunkState {
	var k hunkState
	for _, f := range strings.Fields(line)[1:] {
		if f[0] != '-' && f[0] != '+' {
			break
		}
		start, count, found := strings.Cut(f[1:], ",")
		n := 1
		if found {
			n = atoi(count)
		}
		if f[0] == '+' {
			k.new, k.newLine = n, atoi(start)
			break
		}
		k.old, k.oldLine = append(k.old, n), append(k.oldLine, atoi(start))
	}
	return k
}

// diffPath reads the path of "diff --git a/x b/x" or "diff --cc x". Without rename detection both
// names are the same, so the second half of the line is the name, whatever spaces it has.
func diffPath(line string) string {
	if rest, ok := strings.CutPrefix(line, "diff --git "); ok {
		return strings.TrimPrefix(unquotePath(rest[(len(rest)+1)/2:]), "b/")
	}
	_, rest, _ := strings.Cut(strings.TrimPrefix(line, "diff --"), " ")
	return unquotePath(rest)
}

// unquotePath undoes git's C-style quoting of a name with control characters or quotes.
func unquotePath(p string) string {
	if strings.HasPrefix(p, `"`) {
		if u, err := strconv.Unquote(p); err == nil {
			return u
		}
	}
	return p
}

// readLine returns a line without its newline, and keeps at most maxSearchLine bytes of it.
func readLine(br *bufio.Reader) (line []byte, cut bool, err error) {
	for {
		part, err := br.ReadSlice('\n')
		if room := maxSearchLine - len(line); len(part) > room {
			cut = cut || len(bytes.TrimSuffix(part, []byte{'\n'})) > room
			part = part[:room]
		}
		line = append(line, part...)
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if err != nil && (len(line) == 0 || !errors.Is(err, io.EOF)) {
			return nil, false, err
		}
		return bytes.TrimSuffix(line, []byte{'\n'}), cut, nil
	}
}

func historyMatcher(in searchHistoryIn) (func([]byte) bool, *contract.Error) {
	fold := in.CaseSensitive != nil && !*in.CaseSensitive
	if strings.ContainsAny(in.Query, "\n\x00") {
		return nil, contract.Errorf(contract.InvalidArgument, "query cannot hold a newline or a NUL byte, because the search goes line by line")
	}
	if !in.Regex && !fold {
		q := []byte(in.Query)
		return func(b []byte) bool { return bytes.Contains(b, q) }, nil
	}
	q := in.Query
	if !in.Regex {
		q = regexp.QuoteMeta(q)
	}
	if fold {
		q = "(?i:" + q + ")"
	}
	re, err := regexp.Compile(q)
	if err != nil {
		return nil, contract.Errorf(contract.InvalidArgument, "query is not a valid regular expression: %v", err)
	}
	return re.Match, nil
}

// searchLogSpec pins every option that a config file can change and that the parser or the
// completeness of the search depends on. --no-renames shows a moved file as whole, so content
// moved out of a secret file is searched under its new name. --full-history keeps the side
// branches that git log leaves out when paths are given.
func searchLogSpec(in searchHistoryIn, revs, paths []string) spec {
	args := []string{"log", "-p", "-c", "-U0", "--root", "--format=" + searchFormat, "--encoding=UTF-8", "--full-history",
		"--no-renames", "--no-ext-diff", "--no-textconv", "--no-color", "--no-show-signature", "--no-relative",
		"--src-prefix=a/", "--dst-prefix=b/", "--inter-hunk-context=0", "--submodule=short", "--ignore-submodules=none"}
	if in.Skip > 0 {
		args = append(args, fmt.Sprintf("--skip=%d", in.Skip))
	}
	args = append(args, revs...)
	if len(paths) == 0 {
		args = append(args, "--") // so a revision is never taken for a file of the same name
	}
	return spec{args: args, paths: paths, readOnly: true,
		config: [][2]string{{"log.follow", "false"}, {"log.showRoot", "true"}, {"core.quotePath", "false"}}}
}

func (s *service) searchHistory(ctx context.Context, _ *contract.Call, r *repo, in searchHistoryIn) contract.Result {
	match, e := historyMatcher(in)
	if e != nil {
		return contract.Fail("Invalid query", e)
	}
	paths, e := r.repoPaths(in.Paths)
	if e != nil {
		return contract.Fail("Invalid path", e)
	}
	head := r.head(ctx)
	var revs []string
	switch {
	case in.All && in.Revision != "":
		return contract.Fail("Invalid arguments", contract.Errorf(contract.InvalidArgument, "give revision or all, not both"))
	case in.All:
		revs = []string{"--branches", "--tags"}
		if head != "" {
			revs = append(revs, "HEAD")
		}
	default:
		rev := in.Revision
		if rev == "" {
			rev = "HEAD"
		}
		if e := checkRevision(rev); e != nil {
			return contract.Fail("Invalid revision", e)
		}
		if rev == "HEAD" && head == "" {
			return contract.OK("The repository has no commits yet", map[string]any{"commits": []commitHit{}, "commits_scanned": 0, "complete": true})
		}
		revs = []string{"--end-of-options", rev}
	}
	rules := r.secrets(ctx)
	h := &historySearch{match: match, added: in.Change != "removed", removed: in.Change == "removed" || in.Change == "both",
		secret: func(p string) bool { return !rules.None() && rules.Match(p) }, limit: atLeast(in.Limit, 50),
		room: s.srv.MaxResponseBytes() * 6 / 10, secretAt: map[string]*secretSeen{}}

	// git writes into a pipe that the search reads, so a long history is never held in memory.
	// A full page stops git.
	gitCtx, stopGit := context.WithCancel(ctx)
	defer stopGit()
	pr, pw := io.Pipe()
	readDone := make(chan error, 1)
	go func() {
		err := h.read(pr)
		if h.more {
			stopGit()
		}
		pr.CloseWithError(io.ErrClosedPipe)
		readDone <- err
	}()
	sp := searchLogSpec(in, revs, paths)
	sp.stdout = pw
	out, err := r.try(gitCtx, sp)
	pw.Close()
	readErr := <-readDone
	if ctx.Err() == nil && !h.more {
		switch {
		case err != nil:
			return contract.Fail("Could not search the history", err)
		case out.failed():
			return contract.Fail("Could not search the history", r.fail(ctx, out))
		case readErr != nil:
			return contract.Fail("Could not search the history", contract.Errorf(contract.InternalError, "the output of git could not be read"))
		}
		h.finish()
	}
	return h.result(ctx, r, in, rules)
}

func (h *historySearch) result(ctx context.Context, r *repo, in searchHistoryIn, rules *secretfiles.Rules) contract.Result {
	complete := ctx.Err() == nil && !h.more
	data := map[string]any{"commits": orEmpty(h.hits), "commits_scanned": h.scanned, "complete": complete}
	if !complete {
		data["next_skip"] = in.Skip + h.scanned
	}
	res := contract.OK(fmt.Sprintf("%d commit(s) match, %d scanned", len(h.hits), h.scanned), data)
	if len(h.secrets) > 0 {
		shown, _ := limitList(h.secrets, maxSecretsShown)
		data["secret_files"], data["secret_files_total"] = shown, len(h.secrets)
		res.Warnings = append(res.Warnings, fmt.Sprintf("%d secret file(s) of %s were committed; their content was not searched, see secret_files", len(h.secrets), secretfiles.ConfigFile))
	}
	if err := rules.Err(); err != nil {
		res.Warnings = append(res.Warnings, fmt.Sprintf("%s cannot be used (%v), so every file counts as secret and no file content was searched; fix it", secretfiles.ConfigFile, err))
	}
	if h.binaries > 0 {
		res.Warnings = append(res.Warnings, fmt.Sprintf("%d change(s) of files that git treats as binary were not searched; the first: %s", h.binaries, clip(strings.Join(h.binary, ", "), 1000)))
	}
	if h.cut > 0 {
		res.Warnings = append(res.Warnings, fmt.Sprintf("%d line(s) are longer than %d bytes, and only their start was searched", h.cut, maxSearchLine))
	}
	switch {
	case ctx.Err() != nil:
		code, what := contract.OperationCancelled, "the call was cancelled"
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			code, what = contract.OperationTimeout, "the call reached its time limit"
		}
		res.Summary = "Incomplete: " + res.Summary
		res.Errors = []*contract.Error{contract.Errorf(code, "%s after %d commit(s), so the rest was not searched; call again with skip %d, or narrow the revision or the paths", what, h.scanned, in.Skip+h.scanned)}
	case h.more:
		res.Summary += "; more commits are left"
		res.Warnings = append(res.Warnings, fmt.Sprintf("the page is full and the rest was not searched; call again with skip %d", in.Skip+h.scanned))
	}
	if out, err := r.try(ctx, spec{args: []string{"rev-parse", "--is-shallow-repository"}, readOnly: true}); err == nil && strings.TrimSpace(out.stdout) == "true" {
		res.Warnings = append(res.Warnings, "the clone is shallow, so older commits are not here and were not searched")
	}
	return res
}

func (s *service) registerSearchTool() {
	addTool(s, contract.Tool{Name: "git_search_history", Title: "Search history", Idempotent: true,
		Description: "Finds the commits that added or removed a text, in the lines of their changes and in their messages; use it before a first push to look for names or keys, or to find when a line came or went. " +
			"query is a literal text, or an RE2 expression with regex true, matched line by line. It searches HEAD's history, a revision or range, or every branch and tag with all true. " +
			"Returns for each commit the paths and line numbers, never the matching text (read it with git_show_commits); removed lines have the numbers of the old file. " +
			"Secret files of nudge.yaml are not searched: secret_files lists those that were committed. Binary files are not searched, and a warning counts them. File names and authors are not searched. " +
			"complete false means that commits are left: call again with skip set to next_skip."},
		s.searchHistory, contract.At("query", contract.Length(1, 1000)), contract.At("paths", contract.Items(1, 100)),
		contract.At("change", contract.Enum("added", "removed", "both")), contract.At("limit", contract.Range(1, 500)), contract.At("skip", contract.Range(0, 10000000)))
}
