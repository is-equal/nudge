package gitops

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/is-equal/nudge/internal/contract"
)

type pathResult struct {
	Path string `json:"path"`
	OK   bool   `json:"ok"`
	*contract.ItemError
}

// perPath runs one command for all paths, and when it fails runs it again for each path, so a
// bad path does not hide the good ones. git fails the whole command on one unknown path before
// it changes anything.
func (r *repo) perPath(ctx context.Context, paths []string, build func([]string) spec) ([]pathResult, []*contract.Error) {
	if _, err := r.run(ctx, build(paths)); err == nil {
		return markAll(paths, true), nil
	} else if len(paths) == 1 {
		return []pathResult{{Path: paths[0], ItemError: contract.AsItem(err)}}, []*contract.Error{err.On(paths[0])}
	}
	var results []pathResult
	var errs []*contract.Error
	for _, p := range paths {
		if _, err := r.run(ctx, build([]string{p})); err != nil {
			results = append(results, pathResult{Path: p, ItemError: contract.AsItem(err)})
			errs = append(errs, err.On(p))
			continue
		}
		results = append(results, pathResult{Path: p, OK: true})
	}
	return results, errs
}

func markAll(paths []string, ok bool) []pathResult {
	results := make([]pathResult, len(paths))
	for i, p := range paths {
		results[i] = pathResult{Path: p, OK: ok}
	}
	return results
}

type pathsOrAll struct {
	target
	Paths []string `json:"paths,omitempty" jsonschema:"files or directories, relative to the repository top level; give exactly one of paths or all"`
	All   bool     `json:"all,omitempty" jsonschema:"every change in the repository; give exactly one of paths or all"`
}

func (r *repo) pathsOrAll(in pathsOrAll) ([]string, *contract.Error) {
	if (len(in.Paths) > 0) == in.All {
		return nil, contract.Errorf(contract.InvalidArgument, "give exactly one of paths or all")
	}
	if in.All {
		return nil, nil
	}
	return r.repoPaths(in.Paths)
}

func (s *service) stageFiles(ctx context.Context, _ *contract.Call, r *repo, in pathsOrAll) contract.Result {
	paths, e := r.pathsOrAll(in)
	if e != nil {
		return contract.Fail("Invalid arguments", e)
	}
	res := contract.Result{Resources: append([]string{r.display()}, paths...)}
	if in.All {
		if _, err := r.run(ctx, spec{args: []string{"add", "-A"}}); err != nil {
			res.Summary, res.Errors = "Could not stage the changes", []*contract.Error{err}
			return res
		}
		res.Summary, res.Data = "Staged all changes", map[string]any{"all": true}
		return res
	}
	results, errs := r.perPath(ctx, paths, func(p []string) spec { return spec{args: []string{"add"}, paths: p} })
	res.Summary = fmt.Sprintf("Staged %d of %d path(s)", len(paths)-len(errs), len(paths))
	res.Data, res.Errors = map[string]any{"semantics": contract.Independent, "results": results, "staged": okPaths(results)}, errs
	return res
}

func okPaths(results []pathResult) []string {
	staged := []string{}
	for _, r := range results {
		if r.OK {
			staged = append(staged, r.Path)
		}
	}
	return staged
}

func (s *service) unstageFiles(ctx context.Context, _ *contract.Call, r *repo, in pathsOrAll) contract.Result {
	paths, e := r.pathsOrAll(in)
	if e != nil {
		return contract.Fail("Invalid arguments", e)
	}
	if in.All {
		paths = []string{"."}
	}
	build := func(p []string) spec { return spec{args: []string{"restore", "--staged"}, paths: p} }
	if r.head(ctx) == "" {
		build = func(p []string) spec { return spec{args: []string{"rm", "--cached", "-r", "--quiet"}, paths: p} }
	}
	res := contract.Result{Resources: append([]string{r.display()}, paths...)}
	results, errs := r.perPath(ctx, paths, build)
	res.Summary = fmt.Sprintf("Unstaged %d of %d path(s)", len(paths)-len(errs), len(paths))
	res.Data, res.Errors = map[string]any{"semantics": contract.Independent, "results": results, "unstaged": okPaths(results)}, errs
	return res
}

type commitIn struct {
	target
	Message      string `json:"message" jsonschema:"the commit message"`
	ExpectedHead string `json:"expected_head,omitempty" jsonschema:"sha that HEAD must still have; protects against another process moving the branch"`
	AllowEmpty   bool   `json:"allow_empty,omitempty" jsonschema:"allow a commit without changes; default false"`
	// Paths stages and commits these paths in one call.
	Paths []string `json:"paths,omitempty" jsonschema:"stage exactly these paths, relative to the repository top level, and commit only them; other staged files stay staged; if the commit fails the staging area is left as it was"`
	// Patch commits only these hunks, so two agents can commit their own changes of one file.
	Patch string `json:"patch,omitempty" jsonschema:"unified diff against HEAD: commit only these hunks; the files on disk and other staged changes stay as they are; not with paths"`
}

// commitPaths commits exactly the given paths with git's own git commit --only, which builds its
// temporary index under index.lock and moves the branch only if HEAD is still the one it read.
// git commit --only knows only paths that are tracked, so each untracked file under the paths is
// first recorded with git add --intent-to-add. If the commit fails, the entries this call
// created and that are still intent-to-add are removed, and the person's staged changes stay as
// they were. Tracked paths are never touched before the commit, because git add would stage a
// deletion even with --intent-to-add. missing lists the created entries that the new commit lacks,
// see lostEntries.
func (r *repo) commitPaths(ctx context.Context, in commitIn, paths []string, base string) (out output, missing []string, e *contract.Error) {
	list, err := r.readAll(ctx, spec{args: []string{"ls-files", "--others", "--exclude-standard", "-z"}, paths: paths})
	if err != nil {
		return output{}, nil, err
	}
	// git lists an embedded repository as "sub/", and its index entry is "sub".
	var created []string
	for _, p := range splitNul(list) {
		created = append(created, strings.TrimSuffix(p, "/"))
	}
	fail := func(cause *contract.Error) *contract.Error {
		if cleanErr := r.dropIntentToAdd(ctx, paths, created); cleanErr != nil {
			return contract.Errorf(cause.Code, "%s Some intent-to-add entries could not be removed (%s); check git_get_status", cause.Message, cleanErr.Message)
		}
		return cause
	}
	if len(created) > 0 {
		var names strings.Builder
		for _, p := range created {
			names.WriteString(literalPathspec(p) + "\x00")
		}
		if _, err := r.run(ctx, spec{args: []string{"add", "--intent-to-add", "--pathspec-from-file=-", "--pathspec-file-nul"}, stdin: names.String()}); err != nil {
			return output{}, nil, fail(err)
		}
	}
	args := []string{"commit", "-F", "-", "--only"}
	if in.AllowEmpty {
		args = append(args, "--allow-empty")
	}
	out, runErr := r.try(ctx, spec{args: args, paths: paths, stdin: in.Message})
	if runErr != nil {
		return out, nil, fail(runErr)
	}
	if out.failed() {
		cause := r.commitFailure(ctx, out)
		if cause.Code == contract.ResourceNotFound || cause.Code == contract.InvalidState {
			if lost := r.lostEntries(ctx, ":", paths, created); len(lost) > 0 {
				cause = contract.Errorf(contract.ConcurrentModification,
					"the intent-to-add entry this call had just added for %s left the staging area during the call; the file on disk is unchanged; retry (git said: %s)", lost[0], tail(out))
			}
		}
		return out, nil, fail(r.raced(ctx, cause, out, base, in.Message))
	}
	return out, r.lostEntries(ctx, "HEAD", paths, created), nil
}

// lostEntries lists the created entries that are not in the index (where ":") or in the tree of
// a commit. Such an entry left the staging area during the call. The known cause: git commit
// --only reads the index before it takes index.lock (prepare_index in builtin/commit.c) and then
// writes what it read back, so a git commit --only of a process that git-mcp's repository lock
// does not cover can write an older index over this call's git add --intent-to-add. git then says
// that the path did not match or that nothing changed, or, when other paths had changes, the
// commit lands without it. The file stays on disk, untracked.
func (r *repo) lostEntries(ctx context.Context, where string, paths, created []string) []string {
	if len(created) == 0 {
		return nil
	}
	args := []string{"ls-files", "-z"}
	if where != ":" {
		args = []string{"ls-tree", "-r", "-z", "--name-only", where}
	}
	known, err := r.readAll(ctx, spec{args: args, paths: paths})
	if err != nil {
		return nil
	}
	have := map[string]bool{}
	for _, p := range splitNul(known) {
		have[p] = true
	}
	var lost []string
	for _, p := range created {
		if !have[p] {
			lost = append(lost, p)
		}
	}
	return lost
}

// emptyMessageAbort is git's answer when the message it read back from .git/COMMIT_EDITMSG is
// empty. Every commit in the repository writes that one file, so a concurrent commit can empty it
// under this one.
const emptyMessageAbort = "Aborting commit due to empty commit message"

// raced turns a failure that a concurrent commit explains into CONCURRENT_MODIFICATION, when HEAD
// moved during the call: nothing left to commit, or an empty message read back from the shared
// COMMIT_EDITMSG. Without a move, the error stays as it is, and so does an empty-message abort
// for a message that has only comment lines, which commit.cleanup=strip empties.
func (r *repo) raced(ctx context.Context, cause *contract.Error, out output, base, message string) *contract.Error {
	emptied := strings.Contains(out.stderr, emptyMessageAbort)
	if cause.Code != contract.InvalidState && !emptied {
		return cause
	}
	if emptied && message != "" && !r.hasContent(ctx, message) {
		return cause
	}
	if moved := r.movedDuring(ctx, base); moved != nil {
		return moved
	}
	return cause
}

// hasContent tells whether a message keeps a line once the comment lines are stripped, as
// commit.cleanup=strip does. The comment prefix is core.commentString or core.commentChar, "#" by
// default; with "auto" git picks one the message does not use, so nothing is a comment.
func (r *repo) hasContent(ctx context.Context, message string) bool {
	prefix := "#"
	for _, key := range []string{"core.commentChar", "core.commentString"} {
		if out, err := r.try(ctx, spec{args: []string{"config", "--get", key}, readOnly: true}); err == nil && !out.failed() {
			prefix = strings.TrimRight(out.stdout, "\n")
		}
	}
	for _, line := range strings.Split(message, "\n") {
		if strings.TrimSpace(line) != "" && (prefix == "auto" || prefix == "" || !strings.HasPrefix(line, prefix)) {
			return true
		}
	}
	return false
}

// intentToAdd lists the entries of paths that are intent-to-add, from git ls-files --debug, whose
// flags carry the intent-to-add bit (0x20000000). The output is "<header>\0<debug text><header>\0...".
func (r *repo) intentToAdd(ctx context.Context, paths []string) (map[string]bool, *contract.Error) {
	raw, err := r.readAll(ctx, spec{args: []string{"ls-files", "--debug", "--stage", "-z"}, paths: paths})
	if err != nil {
		return nil, err
	}
	entries := map[string]bool{}
	parts := strings.Split(raw, "\x00")
	for i := 0; i+1 < len(parts); i++ {
		_, path, found := strings.Cut(parts[i], "\t")
		m := debugFlags.FindStringSubmatchIndex(parts[i+1])
		if !found || m == nil {
			continue
		}
		flags, perr := strconv.ParseUint(parts[i+1][m[2]:m[3]], 16, 64)
		if perr == nil && flags&0x20000000 != 0 {
			entries[path] = true
		}
		parts[i+1] = parts[i+1][m[1]:]
	}
	return entries, nil
}

var debugFlags = regexp.MustCompile(`(?s)\A.*?flags: ([0-9a-f]+)\n`)

// dropIntentToAdd removes the entries this call created, if they are still intent-to-add, whatever
// the state of the worktree file. Git has no single command that removes an entry only if it still
// is intent-to-add, so this reads the entries and then removes them. A git add by another process
// between the two commands is lost; the window is the time of two git processes. It uses its own
// context, because the call's may be over.
func (r *repo) dropIntentToAdd(callCtx context.Context, paths, created []string) *contract.Error {
	if len(created) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(callCtx), 10*time.Second)
	defer cancel()
	still, err := r.intentToAdd(ctx, paths)
	if err != nil {
		return err
	}
	var stdin strings.Builder
	for _, p := range created {
		if still[p] {
			stdin.WriteString(p + "\x00")
		}
	}
	if stdin.Len() == 0 {
		return nil
	}
	_, err = r.run(ctx, spec{args: []string{"update-index", "-z", "--force-remove", "--stdin"}, stdin: stdin.String()})
	return err
}

// interrupted reports a call that a timeout or a cancel stopped. It reads HEAD with a fresh
// context and says whether git's change was made, because git may have moved the branch before a
// slow hook was stopped. mine tells that the new HEAD is this call's own work; when HEAD moved but
// mine cannot say yes, another process may have moved it, and the answer is "unknown". kind is
// "commit" or "amend".
func (r *repo) interrupted(ctx context.Context, kind, before string, res contract.Result, mine func(ctx context.Context, head string) bool) contract.Result {
	fresh, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	head := r.head(fresh)
	code, summary := contract.OperationCancelled, "Cancelled during the "+kind
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		code, summary = contract.OperationTimeout, "The "+kind+" timed out"
	}
	key := map[string]string{"commit": "commit_created", "amend": "amended"}[kind]
	var verdict any = false
	state := fmt.Sprintf("the %s was not made", kind)
	switch {
	case head == "" || head == before:
	case mine(fresh, head):
		verdict, state = true, fmt.Sprintf("the %s WAS made: HEAD is now %s; do not repeat it", kind, head)
	default:
		verdict, state = "unknown", fmt.Sprintf("HEAD moved to %s, but it may be another process's commit and not this call's; check git_get_log before you retry", head)
	}
	data := map[string]any{key: verdict}
	if verdict != false {
		data["sha"], data["short"] = head, shortCommit(head)
	}
	res.Summary, res.Data = summary, data
	res.Errors = []*contract.Error{contract.Errorf(code, "the call stopped before git finished; %s. Check git_get_status before you retry", state)}
	return res
}

// firstParent returns the first parent of a commit, "" for a root commit.
func (r *repo) firstParent(ctx context.Context, sha string) (string, bool) {
	out, err := r.try(ctx, spec{args: []string{"rev-list", "--parents", "-n", "1", sha}, readOnly: true})
	if err != nil || out.failed() {
		return "", false
	}
	fields := strings.Fields(out.stdout)
	if len(fields) > 1 {
		return fields[1], true
	}
	return "", true
}

// sameMessage compares a commit's message with a wanted one the way git stores it: trailing
// spaces and blank lines at the ends are not part of it.
func (r *repo) sameMessage(ctx context.Context, sha, want string) bool {
	out, err := r.try(ctx, spec{args: []string{"log", "-1", "--format=%B", sha}, readOnly: true})
	return err == nil && !out.failed() && normalizeMessage(out.stdout) == normalizeMessage(want)
}

func (r *repo) messageOf(ctx context.Context, sha string) string {
	out, err := r.try(ctx, spec{args: []string{"log", "-1", "--format=%B", sha}, readOnly: true})
	if err != nil || out.failed() {
		return ""
	}
	return out.stdout
}

func normalizeMessage(m string) string {
	lines := strings.Split(m, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " \t\r")
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// ourCommit tells that head is the commit this call made: its first parent is the HEAD before the
// call, its message is the call's, and, with paths, the paths in the worktree match it.
func (r *repo) ourCommit(ctx context.Context, before, message string, paths []string) func(context.Context, string) bool {
	return func(ctx context.Context, head string) bool {
		parent, found := r.firstParent(ctx, head)
		if !found || parent != before || !r.sameMessage(ctx, head, message) {
			return false
		}
		if len(paths) == 0 {
			return true
		}
		out, err := r.try(ctx, spec{args: []string{"diff", "--quiet", "HEAD"}, paths: paths, readOnly: true})
		if err != nil || out.code != 0 {
			return false
		}
		rest, err2 := r.readAll(ctx, spec{args: []string{"ls-files", "--others", "--exclude-standard", "-z"}, paths: paths})
		return err2 == nil && rest == ""
	}
}

// signingFailure tells whether a failed commit failed because signing did.
func (r *repo) signingFailure(ctx context.Context, out output) bool {
	text := out.stderr
	for _, p := range signingRule.patterns {
		if strings.Contains(text, p) {
			return true
		}
	}
	return strings.Contains(text, "failed to write commit object") && r.signingEnabled(ctx)
}

// commitFailure reports a failed commit. Unless signing failed, the cause is a hook or the
// message, so the answer carries what git printed.
func (r *repo) commitFailure(ctx context.Context, out output) *contract.Error {
	if isLockFailure(out.stderr) {
		return lockRule.build(out)
	}
	text := out.stderr + "\n" + out.stdout
	for _, p := range []string{"nothing to commit", "no changes added to commit", "nothing added to commit"} {
		if strings.Contains(text, p) {
			return contract.Errorf(contract.InvalidState, "the given paths have no changes to commit")
		}
	}
	if strings.Contains(text, "did not match any") {
		return contract.Errorf(contract.ResourceNotFound, "a given path is not known to git and not a file; check the paths (git said: %s)", tail(out))
	}
	if r.signingFailure(ctx, out) {
		return signingRule.build(out)
	}
	return contract.Errorf(contract.GitCommandFailed, "git refused the commit; a hook or the message may be the cause (git said: %s)", tail(out))
}

func (r *repo) hasStagedChanges(ctx context.Context) bool {
	out, err := r.try(ctx, spec{args: []string{"diff", "--cached", "--quiet"}, readOnly: true})
	return err == nil && out.code == 1
}

func (s *service) createCommit(ctx context.Context, _ *contract.Call, r *repo, in commitIn) contract.Result {
	if strings.TrimSpace(in.Message) == "" {
		return contract.Fail("Invalid message", contract.Errorf(contract.InvalidArgument, "the commit message is empty"))
	}
	if e := r.requireHead(ctx, in.ExpectedHead); e != nil {
		return contract.Fail("HEAD moved", e)
	}
	res := contract.Result{Resources: []string{r.display()}}
	before := r.head(ctx)
	base := cmp.Or(in.ExpectedHead, before)
	if in.Patch != "" {
		if len(in.Paths) > 0 || in.AllowEmpty {
			return contract.Fail("Invalid arguments", contract.Errorf(contract.InvalidArgument, "patch goes with neither paths nor allow_empty"))
		}
		return r.commitPatch(ctx, in, res, before, base)
	}
	if len(in.Paths) > 0 {
		paths, e := r.repoPaths(in.Paths)
		if e != nil {
			return contract.Fail("Invalid path", e)
		}
		if op := r.inProgress(ctx); op != opNone {
			return contract.Fail("Operation in progress", contract.Errorf(contract.InvalidState, "a %s is in progress, which git does not allow a commit of selected paths in; stage with git_stage_files and commit without paths", op))
		}
		res.Resources = append(res.Resources, paths...)
		out, missing, err := r.commitPaths(ctx, in, paths, base)
		if ctx.Err() != nil {
			return r.interrupted(ctx, "commit", before, res, r.ourCommit(ctx, before, in.Message, paths))
		}
		if err != nil {
			res.Summary, res.Errors = "The commit failed", []*contract.Error{err}
			return res
		}
		res = r.committed(ctx, res, out)
		if len(missing) > 0 {
			// The commit landed, so the call succeeded; it says plainly what the commit lacks.
			res.Data.(map[string]any)["not_committed"] = missing
			res.Summary += fmt.Sprintf(", but without %d new file(s)", len(missing))
			res.Warnings = append(res.Warnings, fmt.Sprintf("the commit landed without %s: the intent-to-add entries this call had added left the staging area during the call. The files are unchanged on disk and untracked; commit them with another git_create_commit with paths", strings.Join(missing, ", ")))
		}
		return res
	}
	if !in.AllowEmpty && !r.hasStagedChanges(ctx) && r.inProgress(ctx) == opNone {
		if e := r.movedDuring(ctx, base); e != nil {
			return contract.Fail("HEAD moved", e)
		}
		return contract.Fail("Nothing to commit", contract.Errorf(contract.InvalidState,
			"nothing is staged; stage files with git_stage_files first. If you staged files, another process may have committed them: check git_get_log, and pass expected_head so that such a race reports CONCURRENT_MODIFICATION"))
	}
	args := []string{"commit", "-F", "-"}
	if in.AllowEmpty {
		args = append(args, "--allow-empty")
	}
	out, err := r.try(ctx, spec{args: args, stdin: in.Message})
	if ctx.Err() != nil {
		return r.interrupted(ctx, "commit", before, res, r.ourCommit(ctx, before, in.Message, nil))
	}
	if err != nil {
		res.Summary, res.Errors = "Could not commit", []*contract.Error{err}
		return res
	}
	if out.failed() {
		res.Summary, res.Errors = "The commit failed", []*contract.Error{r.raced(ctx, r.commitFailure(ctx, out), out, base, in.Message)}
		return res
	}
	return r.committed(ctx, res, out)
}

// movedDuring reports a HEAD that moved since before: expected_head, or the HEAD the call read
// when it started. A commit without paths commits the whole staging area, which all processes
// share, so a commit of another process in between, or of a hook, takes what was staged with it,
// and git then finds nothing to commit. That is a concurrent change, not a state the caller made.
func (r *repo) movedDuring(ctx context.Context, before string) *contract.Error {
	head := r.head(ctx)
	if head == before {
		return nil
	}
	return contract.Errorf(contract.ConcurrentModification,
		"HEAD moved from %s to %s during the call, and the commit that moved it may hold what was staged. Read git_get_status and git_get_log before you stage and commit again", shortSHA(before), shortSHA(head))
}

func (r *repo) committed(ctx context.Context, res contract.Result, out output) contract.Result {
	res.Resources = append(res.Resources, "HEAD")
	res.Warnings = hookWarnings(out)
	res.Data = r.commitResult(ctx)
	res.Summary = fmt.Sprintf("Committed %s", res.Data.(map[string]any)["short"])
	return res
}

func hookWarnings(out output) []string {
	if text := strings.TrimSpace(out.stderr); text != "" {
		return []string{"git printed: " + clip(redact(text), 1000)}
	}
	return nil
}

func (r *repo) commitResult(ctx context.Context) map[string]any {
	sha := r.head(ctx)
	signed := r.isSigned(ctx, sha)
	status := "none"
	if signed {
		status = r.signatureStatus(ctx, sha)
	}
	return map[string]any{"sha": sha, "short": shortCommit(sha), "branch": r.currentBranch(ctx), "signed": signed, "signature_status": status}
}

func shortCommit(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

type amendIn struct {
	target
	Message      string `json:"message,omitempty" jsonschema:"new message; omit to keep the current one"`
	ExpectedHead string `json:"expected_head" jsonschema:"sha that HEAD must still have"`
}

func (r *repo) countCommits(ctx context.Context, args ...string) int {
	out, err := r.try(ctx, spec{args: append([]string{"rev-list", "--count"}, args...), readOnly: true})
	if err != nil || out.failed() {
		return -1
	}
	return atoi(strings.TrimSpace(out.stdout))
}

// rangePublished tells whether any commit of exclude..include is reachable from a remote-tracking
// branch. Counting with and without --remotes sees a published commit anywhere in the range,
// also behind a merge.
func (r *repo) rangePublished(ctx context.Context, exclude, include string) bool {
	all := r.countCommits(ctx, include, "--not", exclude)
	unpublished := r.countCommits(ctx, include, "--not", exclude, "--remotes")
	return all < 0 || unpublished < 0 || all != unpublished
}

// isPublished tells whether a remote-tracking branch already has the commit.
func (r *repo) isPublished(ctx context.Context, sha string) bool {
	return r.countCommits(ctx, sha, "--not", "--remotes") <= 0
}

func (s *service) amendCommit(ctx context.Context, _ *contract.Call, r *repo, in amendIn) contract.Result {
	old := r.head(ctx)
	if old == "" {
		return contract.Fail("Nothing to amend", contract.Errorf(contract.InvalidState, "the repository has no commits"))
	}
	if e := r.requireHead(ctx, in.ExpectedHead); e != nil {
		return contract.Fail("HEAD moved", e)
	}
	if e := r.requireNoOperation(ctx); e != nil {
		return contract.Fail("Operation in progress", e)
	}
	if r.isPublished(ctx, old) {
		if e := s.srv.RequireDestructive("amending a pushed commit"); e != nil {
			return contract.Fail("Amend refused", e)
		}
	}
	sp := spec{args: []string{"commit", "--amend", "--no-edit"}}
	if in.Message != "" {
		sp = spec{args: []string{"commit", "--amend", "-F", "-"}, stdin: in.Message}
	}
	res := contract.Result{Resources: []string{r.display(), "HEAD"}}
	out, err := r.try(ctx, sp)
	if ctx.Err() != nil {
		return r.interrupted(ctx, "amend", old, res, func(ctx context.Context, head string) bool {
			oldParent, okOld := r.firstParent(ctx, old)
			newParent, okNew := r.firstParent(ctx, head)
			if !okOld || !okNew || oldParent != newParent {
				return false
			}
			if in.Message != "" {
				return r.sameMessage(ctx, head, in.Message)
			}
			return r.sameMessage(ctx, head, r.messageOf(ctx, old))
		})
	}
	if err != nil {
		res.Summary, res.Errors = "Could not amend", []*contract.Error{err}
		return res
	}
	if out.failed() {
		res.Summary, res.Errors = "The amend failed", []*contract.Error{r.raced(ctx, r.commitFailure(ctx, out), out, old, in.Message)}
		return res
	}
	data := r.commitResult(ctx)
	data["old_sha"] = old
	res.Data, res.Warnings = data, hookWarnings(out)
	res.Summary = fmt.Sprintf("Amended %s into %s; the old commit stays in the reflog", shortSHA(old), data["short"])
	return res
}

func (s *service) registerCommitTools() {
	sha := contract.Pattern(`^[0-9a-f]{40}([0-9a-f]{24})?$`)
	addTool(s, contract.Tool{Name: "git_stage_files", Title: "Stage files", Effect: contract.Additive, Idempotent: true,
		Description: "Stages the given paths, or every change with all true. Give exactly one of paths or all. It stages nothing more than asked. " +
			"Paths are independent: an unknown path fails alone and the others are staged."},
		s.stageFiles, contract.At("paths", contract.Items(1, 500)))
	addTool(s, contract.Tool{Name: "git_unstage_files", Title: "Unstage files", Effect: contract.Additive, Idempotent: true,
		Description: "Removes the given paths from the staging area, or everything with all true; the files on disk keep their content. Give exactly one of paths or all. " +
			"Paths are independent. It works before the first commit too."},
		s.unstageFiles, contract.At("paths", contract.Items(1, 500)))
	addTool(s, contract.Tool{Name: "git_create_commit", Title: "Create commit", Effect: contract.Additive,
		Description: "Commits what is staged, with the given message. Fails with INVALID_STATE when nothing is staged. " +
			"With paths it stages exactly those paths and commits only them in one call; other staged files stay staged, and if the commit fails or times out the staging area is left as it was. " +
			"With patch it commits only the hunks of a unified diff against HEAD, for a file that also has changes which are not yours: take the patch from git_get_diff with scope all_uncommitted and detail patch, " +
			"check that patch_truncated is false, remove the hunks that are not yours, and keep the file headers and the context lines. The files on disk do not change. Hooks and signing run as in the person's terminal: " +
			"a hook that rejects the commit gives GIT_COMMAND_FAILED with its output, and a signing prompt that was not approved gives SIGNATURE_AUTHORIZATION_REQUIRED, which you retry after the person approves. " +
			"Pass expected_head to be safe against concurrent changes. Returns the sha, branch, whether it is signed and the signature status."},
		s.createCommit, contract.At("paths", contract.Items(1, 500)), contract.At("message", contract.Length(1, 20000)), contract.At("expected_head", sha),
		contract.At("patch", contract.Length(1, 1<<20)))
	addTool(s, contract.Tool{Name: "git_amend_commit", Title: "Amend commit", Effect: contract.Destructive,
		Description: "Replaces the HEAD commit with a new one that has the staged changes and, if given, a new message. expected_head is required. " +
			"Amending a commit that a remote-tracking branch already has needs the server flag --allow-destructive. Returns the old and the new sha; the old commit stays in the reflog."},
		s.amendCommit, contract.At("message", contract.Length(1, 20000)), contract.At("expected_head", sha))
}
