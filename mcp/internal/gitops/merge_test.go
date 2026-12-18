package gitops_test

import (
	"crypto/sha256"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/is-equal/nudge/mcp/internal/contract"
	"github.com/is-equal/nudge/mcp/internal/gitops"
	"github.com/is-equal/nudge/mcp/internal/mcptest"
)

// divergedRepo has main and feature, which both change line two of a.txt.
func divergedRepo(t *testing.T) string {
	t.Helper()
	dir := seededRepo(t)
	git(t, dir, "switch", "-q", "-c", "feature")
	commitFile(t, dir, "a.txt", "one\nfeature\nthree\n", "feat: feature edit")
	git(t, dir, "switch", "-q", "main")
	commitFile(t, dir, "a.txt", "one\nmain\nthree\n", "feat: main edit")
	return dir
}

func treeHash(t *testing.T, dir string) [32]byte {
	t.Helper()
	h := sha256.New()
	filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() && info.Name() == ".git" {
			if info != nil && info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !info.IsDir() {
			b, _ := os.ReadFile(p)
			h.Write([]byte(p))
			h.Write(b)
		}
		return nil
	})
	var sum [32]byte
	copy(sum[:], h.Sum(nil))
	return sum
}

func TestMergePreviewPredictsTheConflictWithoutTouchingTheWorktree(t *testing.T) {
	t.Parallel()
	dir := divergedRepo(t)
	before, indexBefore := treeHash(t, dir), git(t, dir, "status", "--porcelain=v2")
	r := ok(t, connect(t, dir), "git_preview_merge", args{"source": "feature"})
	var d struct {
		Conflicts      []string
		UpToDate       bool   `json:"up_to_date"`
		CanFastForward bool   `json:"can_fast_forward"`
		StateToken     string `json:"state_token"`
		Commits        []any
	}
	r.DataInto(t, &d)
	if len(d.Conflicts) != 1 || d.Conflicts[0] != "a.txt" || d.UpToDate || d.CanFastForward || len(d.Commits) != 1 || d.StateToken == "" {
		t.Fatalf("unexpected preview: %+v", d)
	}
	if treeHash(t, dir) != before || git(t, dir, "status", "--porcelain=v2") != indexBefore || fileExists(filepath.Join(dir, ".git", "MERGE_HEAD")) {
		t.Fatal("the preview must not change the worktree, the index or HEAD")
	}
}

func TestMergePreviewOfAMergedBranchIsUpToDate(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	git(t, dir, "branch", "same")
	r := ok(t, connect(t, dir), "git_preview_merge", args{"source": "same"})
	if !field[bool](t, r, "up_to_date") {
		t.Fatalf("want up to date: %s", r.Data)
	}
}

func TestExecuteMergeWithAStaleTokenIsRefused(t *testing.T) {
	t.Parallel()
	dir := divergedRepo(t)
	c := connect(t, dir)
	token := field[string](t, ok(t, c, "git_preview_merge", args{"source": "feature"}), "state_token")
	commitFile(t, dir, "other.txt", "o", "feat: moved on")
	wantCode(t, c.Call("git_execute_merge", args{"source": "feature", "state_token": token}), contract.ConcurrentModification)
	wantCode(t, c.Call("git_execute_merge", args{"source": "feature", "state_token": "garbage"}), contract.InvalidArgument)
}

func TestMergeConflictCanBeResolvedAndContinued(t *testing.T) {
	t.Parallel()
	dir := divergedRepo(t)
	c := connect(t, dir)
	token := field[string](t, ok(t, c, "git_preview_merge", args{"source": "feature"}), "state_token")
	r := c.Call("git_execute_merge", args{"source": "feature", "state_token": token})
	wantCode(t, r, contract.GitConflict)
	if !strings.Contains(r.Errors[0].Message, "git_continue_operation") {
		t.Fatalf("the message must name the next steps: %s", r.Errors[0].Message)
	}
	var st struct {
		InProgress string `json:"in_progress"`
	}
	ok(t, c, "git_get_status", args{}).DataInto(t, &st)
	if st.InProgress != "merge" {
		t.Fatalf("want a merge in progress, got %q", st.InProgress)
	}
	conf := ok(t, c, "git_get_conflicts", args{"include_content": true})
	var cd struct {
		Files []struct {
			Path, Kind string
			Blocks     []struct{ Ours, Theirs string }
		}
	}
	conf.DataInto(t, &cd)
	if len(cd.Files) != 1 || cd.Files[0].Kind != "both_modified" || cd.Files[0].Blocks[0].Ours != "main\n" || cd.Files[0].Blocks[0].Theirs != "feature\n" {
		t.Fatalf("unexpected conflicts: %+v", cd)
	}
	wantCode(t, c.Call("git_continue_operation", args{}), contract.GitConflict)
	write(t, dir, "a.txt", "one\nmerged\nthree\n")
	ok(t, c, "git_resolve_conflicts", args{"resolutions": []args{{"path": "a.txt", "strategy": "mark_resolved"}}})
	done := ok(t, c, "git_continue_operation", args{})
	if !field[bool](t, done, "finished") || len(strings.Fields(git(t, dir, "log", "-1", "--format=%P"))) != 2 {
		t.Fatalf("want a finished merge commit: %s", done.Data)
	}
}

func TestMarkResolvedRefusesAFileThatStillHasConflictMarkers(t *testing.T) {
	t.Parallel()
	dir := divergedRepo(t)
	c := connect(t, dir)
	token := field[string](t, ok(t, c, "git_preview_merge", args{"source": "feature"}), "state_token")
	c.Call("git_execute_merge", args{"source": "feature", "state_token": token})
	r := c.Call("git_resolve_conflicts", args{"resolutions": []args{{"path": "a.txt", "strategy": "mark_resolved"}}})
	wantCode(t, r, contract.ContentMismatch)
	ok(t, c, "git_resolve_conflicts", args{"resolutions": []args{{"path": "a.txt", "strategy": "theirs"}}})
	if b, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(b) != "one\nfeature\nthree\n" {
		t.Fatalf("theirs must win: %q", b)
	}
}

func TestAbortReturnsToTheStateBeforeTheMerge(t *testing.T) {
	t.Parallel()
	dir := divergedRepo(t)
	c := connect(t, dir)
	head := git(t, dir, "rev-parse", "HEAD")
	token := field[string](t, ok(t, c, "git_preview_merge", args{"source": "feature"}), "state_token")
	c.Call("git_execute_merge", args{"source": "feature", "state_token": token})
	wantCode(t, c.Call("git_abort_operation", args{"operation": "rebase"}), contract.InvalidState)
	ok(t, c, "git_abort_operation", args{"operation": "merge"})
	if git(t, dir, "rev-parse", "HEAD") != head || git(t, dir, "status", "--porcelain") != "" {
		t.Fatal("abort must restore the tree")
	}
	wantCode(t, c.Call("git_continue_operation", args{}), contract.InvalidState)
}

func TestFastForwardMergeMovesTheBranch(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	git(t, dir, "switch", "-q", "-c", "feature")
	want := commitFile(t, dir, "f.txt", "f", "feat: f")
	git(t, dir, "switch", "-q", "main")
	c := connect(t, dir)
	pr := ok(t, c, "git_preview_merge", args{"source": "feature"})
	if !field[bool](t, pr, "can_fast_forward") {
		t.Fatal("want a fast-forward")
	}
	r := ok(t, c, "git_execute_merge", args{"source": "feature", "state_token": field[string](t, pr, "state_token"), "strategy": "ff_only"})
	if git(t, dir, "rev-parse", "HEAD") != want || !field[bool](t, r, "fast_forward") {
		t.Fatalf("unexpected merge: %s", r.Data)
	}
}

func TestRebaseOfPublishedCommitsNeedsTheServerFlag(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	withRemote(t, dir)
	git(t, dir, "switch", "-q", "-c", "topic")
	commitFile(t, dir, "t.txt", "t", "feat: t")
	git(t, dir, "push", "-q", "-u", "origin", "topic")
	git(t, dir, "switch", "-q", "main")
	commitFile(t, dir, "m.txt", "m", "feat: m")
	git(t, dir, "switch", "-q", "topic")
	c := connect(t, dir)
	pr := ok(t, c, "git_preview_rebase", args{"onto": "main"})
	if !field[bool](t, pr, "published") {
		t.Fatalf("the topic commit is on origin: %s", pr.Data)
	}
	in := args{"onto": "main", "state_token": field[string](t, pr, "state_token")}
	wantCode(t, c.Call("git_execute_rebase", in), contract.AuthorizationRequired)
	ok(t, destructive(t, dir), "git_execute_rebase", in)
	if git(t, dir, "merge-base", "--is-ancestor", "main", "HEAD") != "" {
		t.Fatal("topic must sit on top of main")
	}
}

func TestRebaseOfLocalCommitsRunsWithoutTheFlag(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	git(t, dir, "switch", "-q", "-c", "topic")
	commitFile(t, dir, "t.txt", "t", "feat: t")
	git(t, dir, "switch", "-q", "main")
	commitFile(t, dir, "m.txt", "m", "feat: m")
	git(t, dir, "switch", "-q", "topic")
	c := connect(t, dir)
	pr := ok(t, c, "git_preview_rebase", args{"onto": "main"})
	if field[bool](t, pr, "published") {
		t.Fatal("nothing is published")
	}
	ok(t, c, "git_execute_rebase", args{"onto": "main", "state_token": field[string](t, pr, "state_token")})
	if git(t, dir, "log", "--format=%s", "-n", "2") != "feat: t\nfeat: m" {
		t.Fatalf("history: %s", git(t, dir, "log", "--oneline"))
	}
}

func TestRebaseConflictLeavesTheRebaseInProgressAndCanBeContinued(t *testing.T) {
	t.Parallel()
	dir := divergedRepo(t)
	git(t, dir, "switch", "-q", "feature")
	c := connect(t, dir)
	pr := ok(t, c, "git_preview_rebase", args{"onto": "main"})
	if conflicts := field[[]any](t, pr, "predicted_conflicts"); len(conflicts) != 1 {
		t.Fatalf("want a predicted conflict: %s", pr.Data)
	}
	r := c.Call("git_execute_rebase", args{"onto": "main", "state_token": field[string](t, pr, "state_token")})
	wantCode(t, r, contract.GitConflict)
	ok(t, c, "git_resolve_conflicts", args{"resolutions": []args{{"path": "a.txt", "strategy": "ours"}}})
	done := ok(t, c, "git_continue_operation", args{})
	if !field[bool](t, done, "finished") {
		t.Fatalf("the rebase must finish: %s", done.Data)
	}
}

func TestCherryPickAppliesACommitFromAnotherBranch(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	git(t, dir, "switch", "-q", "-c", "feature")
	pick := commitFile(t, dir, "f.txt", "f", "feat: f")
	git(t, dir, "switch", "-q", "main")
	ok(t, connect(t, dir), "git_cherry_pick", args{"commits": []string{pick}})
	if git(t, dir, "log", "-1", "--format=%s") != "feat: f" || !fileExists(filepath.Join(dir, "f.txt")) {
		t.Fatal("the commit must be applied")
	}
}

func TestCherryPickConflictLeavesTheOperationInProgress(t *testing.T) {
	t.Parallel()
	dir := divergedRepo(t)
	c := connect(t, dir)
	wantCode(t, c.Call("git_cherry_pick", args{"commits": []string{"feature"}}), contract.GitConflict)
	var st struct {
		InProgress string `json:"in_progress"`
	}
	ok(t, c, "git_get_status", args{}).DataInto(t, &st)
	if st.InProgress != "cherry_pick" {
		t.Fatalf("got %q", st.InProgress)
	}
	ok(t, c, "git_abort_operation", args{"operation": "cherry_pick"})
}

func TestRevertCreatesACommitThatUndoesTheChange(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	bad := commitFile(t, dir, "bad.txt", "bad", "feat: bad")
	ok(t, connect(t, dir), "git_revert", args{"commits": []string{bad}})
	if fileExists(filepath.Join(dir, "bad.txt")) || !strings.HasPrefix(git(t, dir, "log", "-1", "--format=%s"), "Revert") {
		t.Fatal("the file must be gone and the revert committed")
	}
}

func TestRecoveryFindsACommitLostByAResetAndCreatesABranchForIt(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	lost := commitFile(t, dir, "lost.txt", "x", "feat: precious work")
	git(t, dir, "reset", "-q", "--hard", "HEAD~1")
	c := connect(t, dir)
	pr := ok(t, c, "git_preview_recovery", args{})
	var d struct {
		StateToken string `json:"state_token"`
		Candidates []struct{ SHA, Subject, Source string }
	}
	pr.DataInto(t, &d)
	found := false
	for _, cand := range d.Candidates {
		found = found || cand.SHA == lost && cand.Subject == "feat: precious work"
	}
	if !found {
		t.Fatalf("the lost commit must be a candidate: %+v", d.Candidates)
	}
	in := args{"target": lost, "action": "create_branch", "branch_name": "rescued", "state_token": d.StateToken}
	ok(t, c, "git_execute_recovery", in)
	if git(t, dir, "rev-parse", "rescued") != lost {
		t.Fatal("the branch must point to the lost commit")
	}
	wantCode(t, c.Call("git_execute_recovery", args{"target": lost, "action": "reset_branch", "state_token": d.StateToken}), contract.AuthorizationRequired)
	r := ok(t, destructive(t, dir), "git_execute_recovery", args{"target": lost, "action": "reset_branch", "state_token": d.StateToken})
	if git(t, dir, "rev-parse", "HEAD") != lost || field[string](t, r, "previous_head") == "" {
		t.Fatalf("reset_branch must move HEAD: %s", r.Data)
	}
	wantCode(t, c.Call("git_execute_recovery", args{"target": lost, "action": "create_branch", "branch_name": "again", "state_token": d.StateToken}), contract.ConcurrentModification)
}

func TestMergePreviewWritesNoObjectsToTheRepository(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	git(t, dir, "switch", "-q", "-c", "side")
	commitFile(t, dir, "side.txt", "side\n", "feat: side")
	git(t, dir, "switch", "-q", "main")
	commitFile(t, dir, "main.txt", "main\n", "feat: main")
	before := git(t, dir, "count-objects", "-v")
	cfg := mcptest.Config("git-mcp", dir)
	cfg.Profile = "read"
	cfg.StateDir = t.TempDir()
	c := connectWith(t, cfg, gitops.Options{})
	r := ok(t, c, "git_preview_merge", args{"source": "side"})
	if got := field[float64](t, r, "files_total"); got != 1 {
		t.Fatalf("files_total = %v, want 1 (side.txt)", got)
	}
	if after := git(t, dir, "count-objects", "-v"); after != before {
		t.Fatalf("the preview wrote objects:\nbefore %s\nafter %s", before, after)
	}
	left, _ := os.ReadDir(cfg.StateDir)
	if len(left) != 0 {
		t.Fatalf("the preview left %d entries in the state dir", len(left))
	}
}

func TestExecuteRebaseWithAStaleTokenIsRefused(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	git(t, dir, "switch", "-q", "-c", "topic")
	commitFile(t, dir, "t.txt", "t", "feat: t")
	git(t, dir, "switch", "-q", "main")
	commitFile(t, dir, "m.txt", "m", "feat: m")
	git(t, dir, "switch", "-q", "topic")
	c := connect(t, dir)
	token := field[string](t, ok(t, c, "git_preview_rebase", args{"onto": "main"}), "state_token")
	commitFile(t, dir, "t2.txt", "t2", "feat: t2")
	head := git(t, dir, "rev-parse", "HEAD")
	wantCode(t, c.Call("git_execute_rebase", args{"onto": "main", "state_token": token}), contract.ConcurrentModification)
	if git(t, dir, "rev-parse", "HEAD") != head {
		t.Fatal("a refused rebase must not move HEAD")
	}
}

func TestMergeAndRebaseAreRefusedWhileAnotherOperationIsInProgress(t *testing.T) {
	t.Parallel()
	dir := divergedRepo(t)
	git(t, dir, "branch", "third", "feature")
	c := connect(t, dir)
	token := field[string](t, ok(t, c, "git_preview_merge", args{"source": "feature"}), "state_token")
	wantCode(t, c.Call("git_execute_merge", args{"source": "feature", "state_token": token}), contract.GitConflict)
	// The merge is in progress. HEAD did not move, so the token is still fresh.
	wantCode(t, c.Call("git_execute_merge", args{"source": "feature", "state_token": token}), contract.InvalidState)
	rebase := field[string](t, ok(t, c, "git_preview_rebase", args{"onto": "third"}), "state_token")
	wantCode(t, c.Call("git_execute_rebase", args{"onto": "third", "state_token": rebase}), contract.InvalidState)
	wantCode(t, c.Call("git_cherry_pick", args{"commits": []string{"third"}}), contract.InvalidState)
	wantCode(t, c.Call("git_revert", args{"commits": []string{"third"}}), contract.InvalidState)
	if _, err := os.Stat(filepath.Join(dir, ".git", "MERGE_HEAD")); err != nil {
		t.Fatal("the merge in progress must stay untouched")
	}
}

func TestExpectedHeadIsCheckedByCherryPickRevertAndAmend(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	git(t, dir, "switch", "-q", "-c", "feature")
	pick := commitFile(t, dir, "f.txt", "f", "feat: f")
	git(t, dir, "switch", "-q", "main")
	stale := git(t, dir, "rev-parse", "HEAD")
	commitFile(t, dir, "m.txt", "m", "feat: m")
	head := git(t, dir, "rev-parse", "HEAD")
	c := connect(t, dir)
	for _, tc := range []struct {
		tool string
		in   args
	}{
		{"git_cherry_pick", args{"commits": []string{pick}, "expected_head": stale}},
		{"git_revert", args{"commits": []string{head}, "expected_head": stale}},
		{"git_amend_commit", args{"message": "feat: x", "expected_head": stale}},
	} {
		r := c.Call(tc.tool, tc.in)
		wantCode(t, r, contract.ConcurrentModification)
		if got := git(t, dir, "rev-parse", "HEAD"); got != head {
			t.Fatalf("%s moved HEAD to %s", tc.tool, got)
		}
	}
	ok(t, c, "git_cherry_pick", args{"commits": []string{pick}, "expected_head": head})
}

func TestRecoveryResetKeepIsRefusedWhenLocalChangesConflict(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	lost := commitFile(t, dir, "a.txt", "one\ntwo\nlost\n", "feat: lost work")
	git(t, dir, "reset", "-q", "--hard", "HEAD~1")
	commitFile(t, dir, "b.txt", "b", "feat: b")
	write(t, dir, "a.txt", "local edit\n")
	c := destructive(t, dir)
	token := field[string](t, ok(t, c, "git_preview_recovery", args{}), "state_token")
	head := git(t, dir, "rev-parse", "HEAD")
	r := c.Call("git_execute_recovery", args{"target": lost, "action": "reset_branch", "state_token": token})
	wantCode(t, r, contract.InvalidState)
	if git(t, dir, "rev-parse", "HEAD") != head || git(t, dir, "show", ":a.txt") == "" {
		t.Fatal("a refused reset must not move the branch")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(b) != "local edit\n" {
		t.Fatalf("the local edit must stay: %q", b)
	}
}

func TestApplyStashWithAConflictReturnsGitConflictAndKeepsTheStash(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	write(t, dir, "a.txt", "one\nstashed\nthree\n")
	git(t, dir, "stash", "push", "-q", "-m", "wip")
	commitFile(t, dir, "a.txt", "one\ncommitted\nthree\n", "feat: other edit")
	c := connect(t, dir)
	r := c.Call("git_apply_stash", args{"pop": true})
	wantCode(t, r, contract.GitConflict)
	if !strings.Contains(r.Errors[0].Message, "a.txt") {
		t.Fatalf("the conflicting file must be named: %s", r.Errors[0].Message)
	}
	if got := git(t, dir, "stash", "list"); !strings.Contains(got, "wip") {
		t.Fatalf("the stash must be kept after a conflict: %q", got)
	}
}

func TestPullWithAConflictReturnsGitConflictAndLeavesTheMergeInProgress(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	bare := withRemote(t, dir)
	other := realPath(t, t.TempDir())
	git(t, other, "clone", "-q", bare, "o")
	other = filepath.Join(other, "o")
	commitFile(t, other, "a.txt", "one\nremote\nthree\n", "feat: remote edit")
	git(t, other, "push", "-q")
	commitFile(t, dir, "a.txt", "one\nlocal\nthree\n", "feat: local edit")
	git(t, dir, "config", "pull.rebase", "false")
	c := connect(t, dir)
	ok(t, c, "git_fetch", args{})
	r := c.Call("git_pull", args{})
	wantCode(t, r, contract.GitConflict)
	var st struct {
		InProgress string `json:"in_progress"`
	}
	ok(t, c, "git_get_status", args{}).DataInto(t, &st)
	if st.InProgress != "merge" {
		t.Fatalf("want a merge in progress, got %q", st.InProgress)
	}
}

func TestCherryPickConflictCanBeResolvedAndContinued(t *testing.T) {
	t.Parallel()
	dir := divergedRepo(t)
	c := connect(t, dir)
	wantCode(t, c.Call("git_cherry_pick", args{"commits": []string{"feature"}}), contract.GitConflict)
	ok(t, c, "git_resolve_conflicts", args{"resolutions": []args{{"path": "a.txt", "strategy": "theirs"}}})
	done := ok(t, c, "git_continue_operation", args{})
	if !field[bool](t, done, "finished") || git(t, dir, "log", "-1", "--format=%s") != "feat: feature edit" {
		t.Fatalf("the pick must finish with the original message: %s", done.Data)
	}
}

func TestRevertConflictCanBeContinuedAndAborted(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	first := commitFile(t, dir, "a.txt", "one\nfirst\nthree\n", "feat: first")
	commitFile(t, dir, "a.txt", "one\nsecond\nthree\n", "feat: second")
	c := connect(t, dir)
	wantCode(t, c.Call("git_revert", args{"commits": []string{first}}), contract.GitConflict)
	var st struct {
		InProgress string `json:"in_progress"`
	}
	ok(t, c, "git_get_status", args{}).DataInto(t, &st)
	if st.InProgress != "revert" {
		t.Fatalf("got %q", st.InProgress)
	}
	wantCode(t, c.Call("git_abort_operation", args{"operation": "cherry_pick"}), contract.InvalidState)
	head := git(t, dir, "rev-parse", "HEAD")
	ok(t, c, "git_abort_operation", args{"operation": "revert"})
	if git(t, dir, "rev-parse", "HEAD") != head || git(t, dir, "status", "--porcelain") != "" {
		t.Fatal("abort must restore the state before the revert")
	}
	wantCode(t, c.Call("git_revert", args{"commits": []string{first}}), contract.GitConflict)
	ok(t, c, "git_resolve_conflicts", args{"resolutions": []args{{"path": "a.txt", "strategy": "theirs"}}})
	done := ok(t, c, "git_continue_operation", args{})
	if !field[bool](t, done, "finished") || !strings.HasPrefix(git(t, dir, "log", "-1", "--format=%s"), "Revert") {
		t.Fatalf("the revert must finish: %s", done.Data)
	}
}

func TestCherryPickAndRebaseConflictsCanBeAborted(t *testing.T) {
	t.Parallel()
	dir := divergedRepo(t)
	c := connect(t, dir)
	head := git(t, dir, "rev-parse", "HEAD")
	wantCode(t, c.Call("git_cherry_pick", args{"commits": []string{"feature"}}), contract.GitConflict)
	ok(t, c, "git_abort_operation", args{"operation": "cherry_pick"})
	if git(t, dir, "rev-parse", "HEAD") != head || git(t, dir, "status", "--porcelain") != "" {
		t.Fatal("abort must restore the cherry-pick")
	}
	git(t, dir, "switch", "-q", "feature")
	feature := git(t, dir, "rev-parse", "HEAD")
	token := field[string](t, ok(t, c, "git_preview_rebase", args{"onto": "main"}), "state_token")
	wantCode(t, c.Call("git_execute_rebase", args{"onto": "main", "state_token": token}), contract.GitConflict)
	wantCode(t, c.Call("git_abort_operation", args{"operation": "merge"}), contract.InvalidState)
	ok(t, c, "git_abort_operation", args{"operation": "rebase"})
	if git(t, dir, "rev-parse", "HEAD") != feature || git(t, dir, "branch", "--show-current") != "feature" {
		t.Fatal("abort must return to the branch before the rebase")
	}
}

func TestConflictBlocksCarryTheBaseWithTheDiff3Style(t *testing.T) {
	t.Parallel()
	dir := divergedRepo(t)
	git(t, dir, "config", "merge.conflictStyle", "diff3")
	c := connect(t, dir)
	wantCode(t, c.Call("git_cherry_pick", args{"commits": []string{"feature"}}), contract.GitConflict)
	var d struct {
		Files []struct {
			Blocks []struct{ Ours, Base, Theirs string }
		}
	}
	ok(t, c, "git_get_conflicts", args{"include_content": true}).DataInto(t, &d)
	if len(d.Files) != 1 || len(d.Files[0].Blocks) != 1 {
		t.Fatalf("unexpected conflicts: %+v", d)
	}
	if b := d.Files[0].Blocks[0]; b.Ours != "main\n" || b.Base != "two\n" || b.Theirs != "feature\n" {
		t.Fatalf("unexpected block: %+v", b)
	}
}

func TestRecoveryAcceptsOnlyAFullShaAndRechecksTheBranch(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	lost := commitFile(t, dir, "lost.txt", "x", "feat: lost")
	git(t, dir, "reset", "-q", "--hard", "HEAD~1")
	c := connect(t, dir)
	token := field[string](t, ok(t, c, "git_preview_recovery", args{}), "state_token")
	wantCode(t, c.Call("git_execute_recovery", args{"target": "HEAD@{1}", "action": "create_branch", "branch_name": "r", "state_token": token}), contract.InvalidArgument)
	git(t, dir, "switch", "-q", "-c", "other")
	wantCode(t, c.Call("git_execute_recovery", args{"target": lost, "action": "create_branch", "branch_name": "r", "state_token": token}), contract.ConcurrentModification)
}

func atDate(t *testing.T, day string) {
	t.Helper()
	t.Setenv("GIT_AUTHOR_DATE", "2020-01-"+day+"T12:00:00Z")
	t.Setenv("GIT_COMMITTER_DATE", "2020-01-"+day+"T12:00:00Z")
}

func TestRebaseGateSeesAPublishedCommitInTheMiddleOfTheRange(t *testing.T) {
	dir := seededRepo(t)
	withRemote(t, dir)
	git(t, dir, "switch", "-q", "-c", "side")
	atDate(t, "02")
	commitFile(t, dir, "s.txt", "s", "feat: s")
	git(t, dir, "push", "-q", "origin", "side")
	git(t, dir, "switch", "-q", "main")
	git(t, dir, "switch", "-q", "-c", "topic")
	atDate(t, "01")
	commitFile(t, dir, "t1.txt", "1", "feat: t1")
	atDate(t, "03")
	git(t, dir, "merge", "-q", "--no-ff", "-m", "merge side", "side")
	git(t, dir, "switch", "-q", "main")
	commitFile(t, dir, "m.txt", "m", "feat: m")
	git(t, dir, "switch", "-q", "topic")
	pr := ok(t, connect(t, dir), "git_preview_rebase", args{"onto": "main"})
	if !field[bool](t, pr, "published") {
		t.Fatalf("a published commit in the range must be seen: %s", pr.Data)
	}
}

func TestMergePreviewOfALargeBranchIsBoundedWithExactTotalsAndStillExecutes(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	git(t, dir, "switch", "-q", "-c", "big")
	commitMany(t, dir, 300)
	git(t, dir, "switch", "-q", "main")
	commitFile(t, dir, "m.txt", "m", "feat: m")
	c := smallResponses(t, dir)
	pr := ok(t, c, "git_preview_merge", args{"source": "big"})
	var d struct {
		Commits      []any
		CommitsTotal int    `json:"commits_total"`
		CommitsCut   bool   `json:"commits_truncated"`
		StateToken   string `json:"state_token"`
	}
	pr.DataInto(t, &d)
	if d.CommitsTotal != 300 || !d.CommitsCut || len(d.Commits) == 0 || len(d.Commits) >= 300 {
		t.Fatalf("want a bounded list with the exact total: %d listed, total %d", len(d.Commits), d.CommitsTotal)
	}
	ok(t, c, "git_execute_merge", args{"source": "big", "state_token": d.StateToken})
}

func TestRebasePreviewOfALargeBranchIsBoundedWithAnExactTotal(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	git(t, dir, "switch", "-q", "-c", "big")
	commitMany(t, dir, 300)
	git(t, dir, "switch", "-q", "main")
	commitFile(t, dir, "m.txt", "m", "feat: m")
	git(t, dir, "switch", "-q", "big")
	pr := ok(t, smallResponses(t, dir), "git_preview_rebase", args{"onto": "main"})
	if total := field[float64](t, pr, "commits_total"); total != 300 || !field[bool](t, pr, "commits_truncated") {
		t.Fatalf("want total 300 and truncated: %s", pr.Data)
	}
}

func TestMergePreviewWorksWhenTheRepositoryPathHasColonAndSpaces(t *testing.T) {
	t.Parallel()
	base := realPath(t, t.TempDir())
	dir := filepath.Join(base, "my:proj with space")
	git(t, base, "init", "-q", "-b", "main", dir)
	commitFile(t, dir, "a.txt", "a\n", "init")
	git(t, dir, "checkout", "-q", "-b", "side")
	commitFile(t, dir, "b.txt", "b\n", "side")
	git(t, dir, "checkout", "-q", "main")
	commitFile(t, dir, "c.txt", "c\n", "main")
	r := ok(t, connect(t, dir), "git_preview_merge", args{"source": "side"})
	if field[bool](t, r, "can_fast_forward") {
		t.Fatal("diverged branches cannot fast-forward")
	}
}
