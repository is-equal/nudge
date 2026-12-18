package gitops_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/is-equal/nudge/mcp/internal/contract"
)

func TestAWorktreeCannotBeCreatedInsideTheGitDirectory(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	git(t, dir, "branch", "evil")
	if err := os.Symlink(".git", filepath.Join(dir, "lnk")); err != nil {
		t.Fatal(err)
	}
	c := connect(t, dir)
	for _, p := range []string{".git/hooks", ".GIT/hooks", "sub/.git/x", "lnk/hooks", ".git/worktrees/w"} {
		wantCode(t, c.Call("git_add_worktree", args{"path": p, "branch": "evil"}), contract.PathNotAllowed)
	}
	if fileExists(filepath.Join(dir, ".git", "hooks", "a.txt")) || fileExists(filepath.Join(dir, ".git", "worktrees")) {
		t.Fatal("no worktree may exist inside .git")
	}
}

func TestTagSigningWithoutAMessageIsRefusedInsteadOfOpeningAnEditor(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	marker := filepath.Join(t.TempDir(), "editor-ran")
	editor := filepath.Join(t.TempDir(), "editor")
	if err := os.WriteFile(editor, []byte("#!/bin/sh\ntouch "+marker+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "config", "core.editor", editor)
	git(t, dir, "config", "tag.gpgSign", "true")
	wantCode(t, connect(t, dir).Call("git_create_tag", args{"name": "v1"}), contract.InvalidArgument)
	if fileExists(marker) {
		t.Fatal("the editor must never open")
	}
}

func TestStatusCountsStayExactWhenGitOutputIsLongerThanTheCap(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	for i := 0; i < 600; i++ {
		write(t, dir, fmt.Sprintf("untracked-file-with-a-rather-long-name-%04d.txt", i), "x")
	}
	r := ok(t, smallResponses(t, dir), "git_get_status", args{"max_files": 3})
	var st struct {
		Untracked []any
		Counts    map[string]int
		Truncated bool
	}
	r.DataInto(t, &st)
	if st.Counts["untracked"] != 600 || len(st.Untracked) != 3 || !st.Truncated {
		t.Fatalf("want exact counts and a capped list: %+v", st)
	}
}

func TestDiffThatCannotBeReadWholeIsReportedAndNeverClaimedComplete(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	for i := 0; i < 600; i++ {
		write(t, dir, fmt.Sprintf("untracked-file-with-a-rather-long-name-%04d.txt", i), "x")
	}
	git(t, dir, "add", "-A")
	r := smallResponses(t, dir).Call("git_get_diff", args{"scope": "staged"})
	wantCode(t, r, contract.LimitExceeded)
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

func TestRemovingAWorktreeWithIgnoredFilesIsRefusedWithoutForce(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	write(t, dir, ".gitignore", ".env\n")
	git(t, dir, "add", ".gitignore")
	git(t, dir, "commit", "-q", "-m", "chore: ignore env")
	c := connect(t, dir)
	ok(t, c, "git_add_worktree", args{"path": "trees/w", "new_branch": "wt"})
	env := filepath.Join(dir, "trees", "w", ".env")
	write(t, filepath.Join(dir, "trees", "w"), ".env", "SECRET=1")
	r := c.Call("git_remove_worktree", args{"path": "trees/w"})
	wantCode(t, r, contract.InvalidState)
	if !strings.Contains(r.Errors[0].Message, ".env") || !fileExists(env) {
		t.Fatalf("the ignored file must be named and kept: %+v", r.Errors)
	}
	ok(t, destructive(t, dir), "git_remove_worktree", args{"path": "trees/w", "force": true})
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

func TestAWorktreeCannotBeCreatedInsideAnotherRepositorysGitDirectory(t *testing.T) {
	t.Parallel()
	isolate(t)
	root := realPath(t, t.TempDir())
	a := filepath.Join(root, "a")
	b := filepath.Join(root, "b")
	for _, d := range []string{a, b} {
		os.Mkdir(d, 0o755)
	}
	git(t, a, "init", "-q")
	commitFile(t, a, "a.txt", "a", "feat: a")
	git(t, a, "branch", "evil")
	git(t, root, "init", "-q", "--separate-git-dir", filepath.Join(root, "gd"), b)
	git(t, root, "init", "-q", "--bare", "bare.git")
	c := connect(t, root)
	for _, p := range []string{"gd/hooks", "gd/refs/x", "bare.git/hooks", "bare.git/sub/deep", "a/git~1/x"} {
		wantCode(t, c.Call("git_add_worktree", args{"repo": a, "path": filepath.Join(root, p), "branch": "evil"}), contract.PathNotAllowed)
	}
	if fileExists(filepath.Join(root, "gd", "hooks", "a.txt")) {
		t.Fatal("the worktree must not be created")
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

func TestListingTagsAndBranchesWithASmallLimitWorksInARepositoryWithManyRefs(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	var names []string
	for i := 0; i < 400; i++ {
		names = append(names, fmt.Sprintf("refs/tags/release-candidate-number-%04d", i), fmt.Sprintf("refs/heads/feature/a-long-branch-name-number-%04d", i))
	}
	makeRefs(t, dir, names...)
	c := smallResponses(t, dir)
	for tool, key := range map[string]string{"git_list_tags": "tags", "git_list_branches": "branches"} {
		r := ok(t, c, tool, args{"limit": 2})
		var m map[string]any
		r.DataInto(t, &m)
		if len(m[key].([]any)) != 2 || m["truncated"] != true {
			t.Errorf("%s: want 2 items and truncated: %s", tool, r.Data)
		}
	}
}
