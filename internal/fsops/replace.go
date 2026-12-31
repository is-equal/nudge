package fsops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/is-equal/nudge/internal/contract"
	"github.com/is-equal/nudge/internal/pathglob"
)

// filesystem_replace makes the same replacement in many files. Without a state_token it previews;
// with the token of that preview it applies. The apply turns each file into a write with the hash of
// the content that was searched, so it has the locks, the guards, the backup and the rollback of
// filesystem_apply_changes.

type replaceIn struct {
	OldText        string   `json:"old_text" jsonschema:"the text to replace, every time it occurs; with regex, a Go (RE2) expression"`
	NewText        string   `json:"new_text" jsonschema:"the replacement; empty removes the text; with regex, ${1} or ${name} is a group and $$ is a dollar sign"`
	Regex          bool     `json:"regex,omitempty" jsonschema:"old_text is a regular expression; ^ and $ match at each line, and (?s) lets . match a line end"`
	WholeWord      bool     `json:"whole_word,omitempty" jsonschema:"only where no letter, digit or _ touches the text; not with regex, where \\b does it"`
	Paths          []string `json:"paths,omitempty" jsonschema:"files and directories to change; default is the root"`
	Glob           string   `json:"glob,omitempty" jsonschema:"in the directories, only paths from the root that match, for example src/**/*.{ts,tsx}; a glob without / matches the file name at any depth, and so does each {a,b} alternative without /: write ./AGENTS.md for a file of the root"`
	Extensions     []string `json:"extensions,omitempty" jsonschema:"in the directories, only files with these extensions, without the dot"`
	ExcludeDirs    []string `json:"exclude_dirs,omitempty" jsonschema:"directory names to skip; default node_modules. .git is always skipped"`
	IncludeIgnored bool     `json:"include_ignored,omitempty" jsonschema:"also change what .gitignore ignores; default false"`
	StateToken     string   `json:"state_token,omitempty" jsonschema:"leave out to preview; pass the state_token of the preview, with the same arguments, to apply it"`
}

const (
	maxReplaceFiles   = maxBackupFiles
	maxReplaceMatches = 100_000 // in one file
	maxReplaceSamples = 3       // in one file
)

func (f *server) addReplaceTool() {
	contract.Add(f.s, contract.Tool{
		Name:  "filesystem_replace",
		Title: "Replace in files",
		Description: "Replace the same text, or everything that a regular expression matches, in many files of the project at once; use it instead of sed -i, perl -i or a script. " +
			"Call it twice. Without state_token it changes nothing and returns the number of matches in each file, the first changed lines before and after, and a state_token. " +
			"Check them, then send the same arguments with that state_token to apply: all files change or none does, and filesystem_restore_backup with the returned backup_id undoes it.\n\n" +
			"If a file that matches changed after the preview, the apply fails with CONCURRENT_MODIFICATION and changes nothing; preview again. " +
			"Files that git ignores are left out, and secret, binary and too large files are never changed; the warnings count them. " +
			fmt.Sprintf("At most %d files change in one call. For a change in one or a few files, use filesystem_apply_changes with op edit.", maxReplaceFiles),
		Effect: contract.Destructive,
	}, contract.Schema[replaceIn](
		contract.At("old_text", contract.Length(1, int(f.opts.MaxFileBytes))),
		contract.At("paths", contract.Items(1, 100)),
		contract.At("extensions", contract.Items(1, 50)),
		contract.At("state_token", contract.Pattern(`^[a-f0-9]{64}$`)),
	), f.replace)
}

// replacer finds and replaces in one text. old and new have LF line ends.
type replacer struct {
	old, new  string
	re        *regexp.Regexp // nil for literal text
	wholeWord bool
	limit     int64 // most bytes of a result
}

func newReplacer(in replaceIn, limit int64) (*replacer, *contract.Error) {
	r := &replacer{old: toLF(in.OldText), new: toLF(in.NewText), wholeWord: in.WholeWord, limit: limit}
	if int64(len(in.NewText)) > limit {
		return nil, limited("new_text is over the file size limit", fmt.Sprintf("%d bytes per file", limit), "--max-file-bytes", "replace with a shorter new_text")
	}
	if !in.Regex {
		return r, nil
	}
	if in.WholeWord {
		return nil, contract.Errorf(contract.InvalidArgument, `whole_word cannot be used with regex; put \b in the expression`)
	}
	re, err := regexp.Compile("(?m)" + r.old)
	if err != nil {
		return nil, contract.Errorf(contract.InvalidArgument, "old_text is not a valid regular expression: %v", err)
	}
	r.re = re
	return r, checkGroups(re, r.new)
}

func toLF(s string) string { return strings.ReplaceAll(s, "\r\n", "\n") }

var groupRef = regexp.MustCompile(`\$\$|\$\{([\p{L}\p{Nd}_]+)\}|\$([\p{L}\p{Nd}_]+)`)

// checkGroups refuses a group that the expression does not have. Go replaces such a group with
// nothing, so $1x, which names the group "1x", would delete text without a word.
func checkGroups(re *regexp.Regexp, template string) *contract.Error {
	for _, m := range groupRef.FindAllStringSubmatch(template, -1) {
		name := m[1] + m[2]
		if name == "" {
			continue // $$
		}
		if n, err := strconv.Atoi(name); err == nil && n <= re.NumSubexp() || re.SubexpIndex(name) >= 0 {
			continue
		}
		return contract.Errorf(contract.InvalidArgument,
			"new_text uses the group %q, which old_text does not have; write ${1} when a letter, a digit or _ follows the number, and $$ for a dollar sign", m[0])
	}
	return nil
}

// find returns the matches in text as submatch indexes. more is true when there are too many.
func (r *replacer) find(text string) (matches [][]int, more bool) {
	if r.re != nil {
		matches = r.re.FindAllStringSubmatchIndex(text, maxReplaceMatches+1)
		return matches, len(matches) > maxReplaceMatches
	}
	for at := 0; ; {
		i := strings.Index(text[at:], r.old)
		if i < 0 {
			return matches, false
		}
		start, end := at+i, at+i+len(r.old)
		if r.wholeWord && !wholeWord(text, start, end) {
			_, size := utf8.DecodeRuneInString(text[start:])
			at = start + size
			continue
		}
		if len(matches) == maxReplaceMatches {
			return matches, true
		}
		matches = append(matches, []int{start, end})
		at = end
	}
}

// wholeWord reports whether text[start:end] is not a part of a longer word on either side.
func wholeWord(text string, start, end int) bool {
	before, _ := utf8.DecodeLastRuneInString(text[:start])
	first, _ := utf8.DecodeRuneInString(text[start:end])
	last, _ := utf8.DecodeLastRuneInString(text[start:end])
	after, _ := utf8.DecodeRuneInString(text[end:])
	return !(isWord(before) && isWord(first)) && !(isWord(last) && isWord(after))
}

func isWord(r rune) bool {
	return r == '_' || r != utf8.RuneError && (unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r))
}

// sample is a changed place: the lines of one or more matches, before and after.
type sample struct {
	Line   int    `json:"line"`
	Before string `json:"before"`
	After  string `json:"after"`
}

// replaced is one file with its new content.
type replaced struct {
	at      loc
	sha     string
	text    string
	matches int
	samples []sample
}

// run replaces in text. ok is false when nothing changes. A file whose line ends are all CRLF is
// matched with LF, so $ and \n work, and keeps its CRLF.
func (r *replacer) run(text string) (out replaced, ok bool, e *contract.Error) {
	crlf := strings.Contains(text, "\r\n") && strings.Count(text, "\n") == strings.Count(text, "\r\n")
	src := text
	if crlf {
		src = toLF(text)
	}
	matches, more := r.find(src)
	if more {
		return out, false, limited("the file has too many matches", fmt.Sprintf("%d matches per file", maxReplaceMatches), "", "use a narrower old_text, or leave the file out")
	}
	if len(matches) == 0 {
		return out, false, nil
	}
	var b []byte
	at := 0
	for i := 0; i < len(matches); {
		// A region is the whole lines that hold the match, with the later matches that start in them.
		m := matches[i]
		from := m[0]
		to := lineEnd(src, m)
		regionAt := len(b) + from - at
		for ; i < len(matches) && (matches[i][0] < to || matches[i][0] == from); i++ {
			m = matches[i]
			b = append(b, src[at:m[0]]...)
			if r.re != nil {
				b = r.re.ExpandString(b, r.new, src, m)
			} else {
				b = append(b, r.new...)
			}
			at = m[1]
			to = max(to, lineEnd(src, m))
			if int64(len(b)) > r.limit {
				return out, false, limited("the replacement makes the file too large", fmt.Sprintf("%d bytes per file", r.limit), "--max-file-bytes", "leave the file out, or replace with a shorter new_text")
			}
		}
		if len(out.samples) < maxReplaceSamples {
			lead := lineLead(src, from)
			show := func(s string) string { return cutRunes(strings.TrimSuffix(s, "\n"), maxMatchText) }
			out.samples = append(out.samples, sample{Line: 1 + strings.Count(src[:from], "\n"),
				Before: show(lead + src[from:max(to, at)]), After: show(lead + string(b[regionAt:]) + src[at:max(to, at)])})
		}
	}
	res := string(append(b, src[at:]...))
	if crlf {
		res = strings.ReplaceAll(res, "\n", "\r\n")
	}
	if int64(len(res)) > r.limit {
		return out, false, limited(fmt.Sprintf("the replacement makes the file %d bytes", len(res)), fmt.Sprintf("%d bytes per file", r.limit), "--max-file-bytes", "leave the file out, or replace with a shorter new_text")
	}
	out.text, out.matches = res, len(matches)
	return out, res != text, nil
}

// lineEnd is the end of the line where the match ends, or the end of the match when it takes the
// line end with it.
func lineEnd(s string, m []int) int {
	if m[1] > m[0] && s[m[1]-1] == '\n' {
		return m[1]
	}
	if i := strings.IndexByte(s[m[1]:], '\n'); i >= 0 {
		return m[1] + i
	}
	return len(s)
}

// lineLead is the text before the match on its line, only its end when it is long.
func lineLead(s string, at int) string {
	lead := s[strings.LastIndexByte(s[:at], '\n')+1 : at]
	if n := len(lead) - maxMatchText/4; n > 0 {
		for n < len(lead) && !utf8.RuneStart(lead[n]) {
			n++
		}
		lead = lead[n:]
	}
	return lead
}

// replaceScan is what the search for the text found.
type replaceScan struct {
	hits                   []replaced
	matches                int
	secret, binary, tooBig int
	oldBytes, newBytes     int64
	bad                    unreadable
	warnings               []string
	starts                 []loc
	seen                   map[string]bool
	keep                   bool // keep the new text, for an apply
}

func (f *server) scanReplace(ctx context.Context, ac *access, in replaceIn, r *replacer, keep bool) (*replaceScan, *contract.Error) {
	sc := &replaceScan{seen: map[string]bool{}, keep: keep}
	glob, err := pathglob.Compile(in.Glob)
	if err != nil {
		return sc, contract.Errorf(contract.InvalidArgument, "glob is not valid: %v", err)
	}
	paths := in.Paths
	if len(paths) == 0 {
		paths = []string{""}
	}
	var failed *contract.Error
	for _, p := range paths {
		l, e := f.locateReadable(ac, p)
		if e != nil && failed == nil {
			failed = e // the other paths are still located, so the person gets every question at once
		}
		sc.starts = append(sc.starts, l)
	}
	if failed != nil {
		return sc, failed
	}
	for i, start := range sc.starts {
		st, err := start.root.Stat(start.rel)
		if err != nil {
			return sc, fsError(err, paths[i])
		}
		if !st.IsDir() {
			if at, err := start.root.Lstat(start.rel); err == nil && at.Mode()&fs.ModeSymlink != 0 {
				return sc, contract.Errorf(contract.InvalidState, "the path is a symlink; use the path of the real file").On(paths[i])
			}
			if e := f.guardSecret(start); e != nil {
				return sc, e
			}
			if e := f.scanFile(sc, start, r); e != nil {
				return sc, e
			}
			continue
		}
		s := &searcher{f: f, in: searchIn{Mode: "text"}, glob: glob, excludes: in.ExcludeDirs}
		if s.excludes == nil {
			s.excludes = defaultExcludes
		}
		for _, x := range in.Extensions {
			s.exts = append(s.exts, strings.ToLower(strings.TrimPrefix(x, ".")))
		}
		var warn string
		s.ignores, _, warn = f.ignoreFor(ctx, start, in.IncludeIgnored)
		for _, c := range s.walk(ctx, start) {
			if ctx.Err() != nil {
				break
			}
			if e := f.scanFile(sc, c.at, r); e != nil {
				return sc, e
			}
		}
		if ctx.Err() != nil {
			return sc, stoppedBefore(ctx)
		}
		sc.secret += s.secret
		sc.bad.n += s.bad.n
		sc.bad.first = append(sc.bad.first, s.bad.first...)
		sc.warnings = append(sc.warnings, s.ignores.warning()...)
		if warn != "" {
			sc.warnings = append(sc.warnings, warn)
		}
	}
	return sc, nil
}

func stoppedBefore(ctx context.Context) *contract.Error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return contract.Errorf(contract.OperationTimeout, "the search for the text did not finish in time; nothing was changed; name fewer paths, or narrow glob or extensions")
	}
	return contract.Errorf(contract.OperationCancelled, "the call was cancelled; nothing was changed")
}

// scanFile replaces in one file, in memory.
func (f *server) scanFile(sc *replaceScan, l loc, r *replacer) *contract.Error {
	if sc.seen[l.key()] {
		return nil
	}
	sc.seen[l.key()] = true
	file, st, err := openRead(l)
	if err != nil {
		sc.bad.add(f.display(l))
		return nil
	}
	defer file.Close()
	if st.Size() > f.opts.MaxFileBytes {
		sc.tooBig++
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(file, f.opts.MaxFileBytes+1))
	if err != nil {
		sc.bad.add(f.display(l))
		return nil
	}
	if !looksText(data[:min(len(data), sniffBytes)], len(data) > sniffBytes) {
		sc.binary++
		return nil
	}
	hit, ok, e := r.run(string(data))
	if e != nil {
		return e.On(f.display(l))
	}
	if !ok {
		return nil
	}
	hit.at, hit.sha = l, sha(data)
	// A file that the apply would refuse fails the preview too.
	if e := f.guardPaths(planned{at: l, c: change{Op: "edit"}}); e != nil {
		return e
	}
	if len(sc.hits) == maxReplaceFiles {
		return limited("too many files match", fmt.Sprintf("%d files per call", maxReplaceFiles), "", "split the work by paths, glob or extensions")
	}
	if sc.oldBytes += int64(len(data)); sc.oldBytes > maxBackupBytes {
		return limited("the files that match are too large together", fmt.Sprintf("%d MiB per call, the size of a backup", maxBackupBytes>>20), "", "split the work by paths, glob or extensions")
	}
	if sc.newBytes += int64(len(hit.text)); sc.newBytes > 2*maxBackupBytes {
		return limited("the replacement makes the files too large together", fmt.Sprintf("%d MiB per call", 2*maxBackupBytes>>20), "", "split the work by paths, glob or extensions")
	}
	if !sc.keep {
		hit.text = ""
	}
	sc.matches += hit.matches
	sc.hits = append(sc.hits, hit)
	return nil
}

// token fingerprints the arguments and each file that matches with its content.
func (sc *replaceScan) token(in replaceIn) string {
	in.StateToken = ""
	args, _ := json.Marshal(in)
	lines := make([]string, len(sc.hits))
	for i, h := range sc.hits {
		lines[i] = h.at.key() + "\x00" + h.sha
	}
	slices.Sort(lines)
	return sha([]byte(string(args) + "\n" + strings.Join(lines, "\n")))
}

func (sc *replaceScan) allWarnings() []string {
	out := sc.warnings
	if sc.secret > 0 {
		out = append(out, secretsLeftOut(sc.secret, "searched or changed"))
	}
	if sc.binary > 0 {
		out = append(out, fmt.Sprintf("%d binary or non-UTF-8 files were skipped", sc.binary))
	}
	if sc.tooBig > 0 {
		out = append(out, fmt.Sprintf("%d files over the file size limit (--max-file-bytes) were skipped", sc.tooBig))
	}
	return append(out, sc.bad.warning()...)
}

func (f *server) replace(ctx context.Context, c *contract.Call, in replaceIn) contract.Result {
	r, e := newReplacer(in, f.opts.MaxFileBytes)
	if e != nil {
		return contract.Fail("Invalid replacement", e)
	}
	ac := reading(c)
	if in.StateToken != "" {
		ac = writing(c)
	}
	sc, e := f.scanReplace(ctx, ac, in, r, in.StateToken != "")
	if e != nil {
		return contract.Fail("Nothing changed", e)
	}
	var res contract.Result
	if in.StateToken == "" {
		res = f.previewReplace(in, sc)
	} else {
		res = f.applyReplace(ctx, c, ac, in, sc)
	}
	res.Warnings = append(res.Warnings, sc.allWarnings()...)
	for _, h := range sc.hits {
		res.Resources = append(res.Resources, f.display(h.at))
	}
	return res
}

type replaceFile struct {
	Path    string   `json:"path"`
	Matches int      `json:"matches"`
	Changes []sample `json:"changes,omitempty"`
}

var sedGroup = regexp.MustCompile(`\\[0-9]`)

func (f *server) previewReplace(in replaceIn, sc *replaceScan) contract.Result {
	data := map[string]any{"applied": false, "files_matched": len(sc.hits), "matches": sc.matches}
	if len(sc.hits) == 0 {
		data["files"] = []replaceFile{}
		return contract.OK("Nothing to replace: no file matches", data)
	}
	// Every file with its count comes first; the lines take the room that is left.
	room := f.responseBudget() - envelopeReserve
	files := make([]replaceFile, 0, len(sc.hits))
	for _, h := range sc.hits {
		one := replaceFile{Path: f.display(h.at), Matches: h.matches}
		if room -= jsonSize(one) + 1; room < 0 {
			break
		}
		files = append(files, one)
	}
	for i := range files {
		for _, s := range sc.hits[i].samples {
			if room -= jsonSize(s) + len(`,"changes":[]`); room < 0 {
				break
			}
			files[i].Changes = append(files[i].Changes, s)
		}
	}
	token := sc.token(in)
	data["files"], data["files_truncated"], data["state_token"] = files, len(files) < len(sc.hits), token
	res := contract.OK(fmt.Sprintf("Would replace %d matches in %d files; nothing changed yet. To apply, send the same arguments with state_token", sc.matches, len(sc.hits)), data)
	res.Essentials = map[string]any{"applied": false, "files_matched": len(sc.hits), "matches": sc.matches, "state_token": token}
	if in.Regex && sedGroup.MatchString(in.NewText) {
		res.Warnings = append(res.Warnings, `new_text holds a backslash and a digit, which is plain text here; a group is ${1}`)
	}
	return res
}

func (f *server) applyReplace(ctx context.Context, c *contract.Call, ac *access, in replaceIn, sc *replaceScan) contract.Result {
	record := sha([]byte("replace\x00" + in.StateToken))
	if sc.token(in) != in.StateToken {
		if backup, ok := f.appliedRecord(record); ok {
			return contract.OK("This replacement was already applied, so nothing was changed; undo it with filesystem_restore_backup "+backup,
				map[string]any{"applied": true, "already_applied": true, "files_changed": 0, "backup_id": backup})
		}
		return contract.Fail("Nothing changed: the files differ from the preview", contract.Errorf(contract.ConcurrentModification,
			"the files that match, or the arguments, changed since the preview; call filesystem_replace again without state_token"))
	}
	plan := make([]planned, len(sc.hits))
	for i := range sc.hits {
		h := &sc.hits[i]
		plan[i] = planned{index: i, at: h.at, c: change{Op: "write", Path: f.display(h.at), Content: &h.text, ExpectedSHA256: h.sha}}
	}
	release, e := f.lockWrite(ctx, touchedLocs(plan))
	if e != nil {
		return contract.Fail("Nothing changed: the project is busy", e)
	}
	defer release()
	a := &application{f: f, ac: ac, plan: plan, mode: contract.AllOrNothing, failed: f.checkExpected(plan), operationID: c.OperationID}
	a.data = applyData{Semantics: a.mode, Reversible: true, Results: make([]applyResult, len(plan))}
	for i, p := range plan {
		a.data.Results[i].Path = p.c.Path
	}
	res := a.run(ctx)
	data := map[string]any{"semantics": a.mode, "applied": len(res.Errors) == 0, "files_changed": 0, "backup_id": a.data.BackupID, "rolled_back": a.data.RolledBack}
	if len(res.Errors) == 0 {
		f.seal(ac, a.data.BackupID)
		f.recordApplied(record, a.data.BackupID)
		data["files_changed"], data["matches"] = len(plan), sc.matches
		res.Summary = fmt.Sprintf("Replaced %d matches in %d files; undo with filesystem_restore_backup %s", sc.matches, len(plan), a.data.BackupID)
	}
	res.Data, res.Essentials, res.Warnings = data, data, a.warnings
	return res
}
