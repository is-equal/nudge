package gitops_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/is-equal/nudge/internal/contract"
	"github.com/is-equal/nudge/internal/mcptest"
)

func TestBranchCreateSwitchRenameAndDeleteWork(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	c := connect(t, dir)
	ok(t, c, "git_create_branch", args{"name": "feature/x"})
	wantCode(t, c.Call("git_create_branch", args{"name": "feature/x"}), contract.ResourceAlreadyExists)
	ok(t, c, "git_switch_branch", args{"name": "feature/x"})
	if got := git(t, dir, "branch", "--show-current"); got != "feature/x" {
		t.Fatalf("current branch: %s", got)
	}
	ok(t, c, "git_rename_branch", args{"old_name": "feature/x", "new_name": "feature/y"})
	wantCode(t, c.Call("git_delete_branch", args{"name": "feature/y"}), contract.InvalidState)
	ok(t, c, "git_switch_branch", args{"name": "main"})
	r := ok(t, c, "git_delete_branch", args{"name": "feature/y"})
	if !strings.Contains(field[string](t, r, "restore"), "git branch feature/y") {
		t.Fatalf("want a restore command: %s", r.Data)
	}
}

func TestDeletingAnUnmergedBranchNeedsTheForceFlagAndTheServerSwitch(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	git(t, dir, "switch", "-q", "-c", "work")
	commitFile(t, dir, "w.txt", "w\n", "feat: work")
	git(t, dir, "switch", "-q", "main")
	c := connect(t, dir)
	wantCode(t, c.Call("git_delete_branch", args{"name": "work"}), contract.InvalidState)
	wantCode(t, c.Call("git_delete_branch", args{"name": "work", "force": true}), contract.AuthorizationRequired)
	ok(t, destructive(t, dir), "git_delete_branch", args{"name": "work", "force": true})
}

func TestABranchWhoseCommitsWereCherryPickedIsDeletedWithoutForce(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	git(t, dir, "switch", "-q", "-c", "work")
	picked := commitFile(t, dir, "w.txt", "w\n", "feat: work")
	git(t, dir, "branch", "half")
	git(t, dir, "switch", "-q", "half")
	commitFile(t, dir, "h.txt", "h\n", "feat: the other half")
	git(t, dir, "switch", "-q", "main")
	commitFile(t, dir, "m.txt", "m\n", "feat: main moves")
	git(t, dir, "cherry-pick", picked)
	c := connect(t, dir)

	r := c.Call("git_delete_branch", args{"name": "half"})
	wantCode(t, r, contract.InvalidState)
	if m := r.Errors[0].Message; !strings.Contains(m, "1 of its commits") || !strings.Contains(m, "feat: the other half") {
		t.Fatalf("the refusal must name the commit that HEAD lacks: %s", m)
	}

	r = ok(t, c, "git_delete_branch", args{"name": "work"})
	if field[string](t, r, "merged_by") != "cherry_pick" || field[string](t, r, "tip") != picked {
		t.Fatalf("want the deletion of a cherry-picked branch with its tip: %s", r.Data)
	}
	if strings.Contains(git(t, dir, "branch", "--list", "work"), "work") {
		t.Fatal("the branch is still there")
	}
}

func TestOneCallDeletesSeveralBranchesTagsAndStashesEachWithItsOwnResult(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	git(t, dir, "branch", "one")
	git(t, dir, "branch", "two")
	git(t, dir, "tag", "v1")
	git(t, dir, "tag", "v2")
	for _, text := range []string{"first", "second", "third"} {
		write(t, dir, "a.txt", text+"\n")
		git(t, dir, "stash", "push", "-q", "-m", text)
	}
	c := connect(t, dir)
	type result struct {
		Name, Stash string
		OK          bool
		Code        contract.Code `json:"error_code"`
	}
	results := func(r mcptest.Reply) []result {
		var d struct{ Results []result }
		r.DataInto(t, &d)
		return d.Results
	}

	r := c.Call("git_delete_branch", args{"names": []string{"one", "gone", "two"}})
	if got := results(r); r.Success || len(got) != 3 || !got[0].OK || got[1].OK || got[1].Code != contract.ResourceNotFound || !got[2].OK ||
		len(r.Errors) != 1 || r.Errors[0].Target != "gone" {
		t.Fatalf("one missing branch fails alone, and the others are deleted: %s %+v", r.Data, r.Errors)
	}
	if left := git(t, dir, "branch", "--list", "one", "two"); left != "" {
		t.Fatalf("the branches are still there: %s", left)
	}

	if got := results(ok(t, c, "git_delete_tag", args{"names": []string{"v1", "v2"}})); len(got) != 2 || git(t, dir, "tag", "--list") != "" {
		t.Fatalf("both tags must go: %+v", got)
	}

	// The names are the ones of the list before the call: dropping stash@{0} must not make the
	// call drop what was stash@{2} in place of stash@{1}.
	ok(t, c, "git_drop_stash", args{"stashes": []string{"stash@{0}", "stash@{1}"}})
	if left := git(t, dir, "stash", "list", "--format=%gs"); !strings.HasSuffix(left, "first") || strings.Contains(left, "\n") {
		t.Fatalf("only the oldest stash stays: %q", left)
	}

	wantCode(t, c.Call("git_delete_branch", args{"name": "x", "names": []string{"y"}}), contract.InvalidArgument)
	wantCode(t, c.Call("git_delete_tag", args{}), contract.InvalidArgument)
}

func TestRestoreFilesDiscardsChangesAndItsBackupUndoesIt(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	write(t, dir, "b.txt", "b\n")
	write(t, dir, "c.txt", "c\n")
	git(t, dir, "add", "--", "b.txt", "c.txt")
	git(t, dir, "commit", "-q", "-m", "feat: add b and c")
	write(t, dir, "a.txt", "the work of an agent\n")
	write(t, dir, "b.txt", "staged\n")
	git(t, dir, "add", "--", "b.txt")
	write(t, dir, "b.txt", "staged and then changed\n")
	write(t, dir, "new.txt", "new\n")
	stashes := git(t, dir, "stash", "list")
	c := connect(t, dir)
	read := func(name string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	var d struct {
		Backup  struct{ ID string }
		Results []struct {
			Path, Status string
			OK           bool
			Code         contract.Code `json:"error_code"`
		}
		Restored []string
	}
	r := c.Call("git_restore_files", args{"paths": []string{"a.txt", "b.txt", "c.txt", "new.txt"}})
	r.DataInto(t, &d)
	want := []string{"restored", "staged_differs", "unchanged", "not_in_source"}
	for i, w := range want {
		if len(d.Results) != len(want) || d.Results[i].Status != w {
			t.Fatalf("result %d: want %s, got %s", i, w, r.Data)
		}
	}
	if d.Results[1].Code != contract.InvalidState || d.Results[3].Code != contract.ResourceNotFound || len(r.Errors) != 2 {
		t.Fatalf("the refused paths need their codes: %s %+v", r.Data, r.Errors)
	}
	if got := read("a.txt"); got != "one\ntwo\nthree\n" {
		t.Fatalf("a.txt must have the content of HEAD, got %q", got)
	}
	if read("b.txt") != "staged and then changed\n" || read("new.txt") != "new\n" {
		t.Fatal("a refused file must stay as it was")
	}
	if !strings.HasPrefix(d.Backup.ID, "bk_") || git(t, dir, "stash", "list") != stashes || git(t, dir, "for-each-ref", "refs/nudge") != "" {
		t.Fatalf("the backup has an id and leaves nothing in the repository: %s", r.Data)
	}

	// The undo brings the file back as it was: changed and not staged.
	r = ok(t, c, "git_restore_files", args{"backup": d.Backup.ID})
	if got := read("a.txt"); got != "the work of an agent\n" {
		t.Fatalf("the backup must undo the call, got %q", got)
	}
	if staged := git(t, dir, "diff", "--cached", "--name-only"); strings.Contains(staged, "a.txt") {
		t.Fatalf("the undo must leave the staging area as it is, staged: %s", staged)
	}
	first := d.Backup.ID
	r.DataInto(t, &d)
	if d.Backup.ID == first || len(d.Restored) != 1 {
		t.Fatalf("the undo keeps its own backup: %s", r.Data)
	}
	if r := ok(t, c, "git_restore_files", args{"backup": first}); !strings.Contains(r.Summary, "1 had that content already") {
		t.Fatalf("a second undo changes nothing: %s", r.Summary)
	}
	wantCode(t, c.Call("git_restore_files", args{"backup": "bk_20200101T000000000000Z_00000000"}), contract.ResourceNotFound)
	wantCode(t, c.Call("git_restore_files", args{"backup": first, "source": "HEAD"}), contract.InvalidArgument)
	wantCode(t, c.Call("git_restore_files", args{}), contract.InvalidArgument)
}

func TestSwitchingNeverDiscardsLocalChanges(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	git(t, dir, "switch", "-q", "-c", "other")
	commitFile(t, dir, "a.txt", "other version\n", "feat: other")
	git(t, dir, "switch", "-q", "main")
	write(t, dir, "a.txt", "local edit\n")
	wantCode(t, connect(t, dir).Call("git_switch_branch", args{"name": "other"}), contract.InvalidState)
	if git(t, dir, "show", ":a.txt") == "" || !strings.Contains(git(t, dir, "diff", "--stat"), "a.txt") {
		t.Fatal("the local edit must stay")
	}
}

func TestStagingStagesOnlyTheGivenPaths(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	write(t, dir, "x.txt", "x")
	write(t, dir, "y.txt", "y")
	c := connect(t, dir)
	r := c.Call("git_stage_files", args{"paths": []string{"x.txt", "missing.txt"}})
	wantCode(t, r, contract.ResourceNotFound)
	if got := git(t, dir, "diff", "--cached", "--name-only"); got != "x.txt" {
		t.Fatalf("only x.txt must be staged, got %q", got)
	}
	var d struct {
		Results []struct {
			Path string
			OK   bool
		}
	}
	r.DataInto(t, &d)
	if len(d.Results) != 2 || !d.Results[0].OK || d.Results[1].OK {
		t.Fatalf("want independent results: %+v", d.Results)
	}
}

func TestStagingNeedsExactlyOneOfPathsOrAll(t *testing.T) {
	t.Parallel()
	c := connect(t, seededRepo(t))
	wantCode(t, c.Call("git_stage_files", args{}), contract.InvalidArgument)
	wantCode(t, c.Call("git_stage_files", args{"paths": []string{"a.txt"}, "all": true}), contract.InvalidArgument)
}

func TestStagingAllStagesEverything(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	write(t, dir, "x.txt", "x")
	write(t, dir, "a.txt", "edited\n")
	ok(t, connect(t, dir), "git_stage_files", args{"all": true})
	if got := git(t, dir, "diff", "--cached", "--name-only"); got != "a.txt\nx.txt" {
		t.Fatalf("got %q", got)
	}
}

func TestStagingTreatsGlobCharactersAsLiteralNames(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	write(t, dir, "one.txt", "1")
	write(t, dir, "two.txt", "2")
	wantCode(t, connect(t, dir).Call("git_stage_files", args{"paths": []string{"*.txt"}}), contract.ResourceNotFound)
	if got := git(t, dir, "diff", "--cached", "--name-only"); got != "" {
		t.Fatalf("a glob must not match: %q", got)
	}
}

func TestUnstagingWorksBeforeTheFirstCommit(t *testing.T) {
	t.Parallel()
	dir := newRepo(t)
	write(t, dir, "x.txt", "x")
	git(t, dir, "add", "x.txt")
	ok(t, connect(t, dir), "git_unstage_files", args{"paths": []string{"x.txt"}})
	if got := git(t, dir, "status", "--porcelain"); got != "?? x.txt" {
		t.Fatalf("want x.txt untracked: %q", got)
	}
}

func TestUnstagingAllKeepsTheFilesOnDisk(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	write(t, dir, "a.txt", "edited\n")
	write(t, dir, "x.txt", "x")
	git(t, dir, "add", "-A")
	ok(t, connect(t, dir), "git_unstage_files", args{"all": true})
	if got := git(t, dir, "diff", "--cached", "--name-only"); got != "" {
		t.Fatalf("nothing must stay staged: %q", got)
	}
	if got := git(t, dir, "status", "--porcelain"); !strings.Contains(got, "M a.txt") {
		t.Fatalf("the edit must stay: %q", got)
	}
}

func TestCommitCreatesTheCommitFromStagedFilesOnly(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	write(t, dir, "x.txt", "x")
	write(t, dir, "y.txt", "y")
	git(t, dir, "add", "x.txt")
	c := connect(t, dir)
	r := ok(t, c, "git_create_commit", args{"message": "feat: add x\n\nbody line"})
	if field[bool](t, r, "signed") || git(t, dir, "log", "-1", "--format=%B") != "feat: add x\n\nbody line" {
		t.Fatalf("unexpected commit: %s", r.Data)
	}
	if git(t, dir, "show", "--name-only", "--format=", "HEAD") != "x.txt" {
		t.Fatal("only x.txt belongs to the commit")
	}
}

func TestCommitWithNothingStagedIsAnInvalidState(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	write(t, dir, "x.txt", "x")
	wantCode(t, connect(t, dir).Call("git_create_commit", args{"message": "feat: nothing"}), contract.InvalidState)
}

func TestCommitRefusesAStaleExpectedHead(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	stale := git(t, dir, "rev-parse", "HEAD")
	commitFile(t, dir, "b.txt", "b", "feat: b")
	write(t, dir, "x.txt", "x")
	git(t, dir, "add", "x.txt")
	r := connect(t, dir).Call("git_create_commit", args{"message": "feat: x", "expected_head": stale})
	wantCode(t, r, contract.ConcurrentModification)
	if !r.Errors[0].Retryable {
		t.Fatal("a concurrent modification is retryable")
	}
}

func TestAmendOfAPushedCommitNeedsTheServerFlag(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	withRemote(t, dir)
	head := git(t, dir, "rev-parse", "HEAD")
	wantCode(t, connect(t, dir).Call("git_amend_commit", args{"message": "feat: reworded", "expected_head": head}), contract.AuthorizationRequired)
	r := ok(t, destructive(t, dir), "git_amend_commit", args{"message": "feat: reworded", "expected_head": head})
	if field[string](t, r, "old_sha") != head || git(t, dir, "log", "-1", "--format=%s") != "feat: reworded" {
		t.Fatalf("amend did not work: %s", r.Data)
	}
}

func TestAmendOfALocalCommitNeedsNoFlag(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	head := git(t, dir, "rev-parse", "HEAD")
	ok(t, connect(t, dir), "git_amend_commit", args{"message": "feat: reworded", "expected_head": head})
	if git(t, dir, "rev-parse", "HEAD") == head {
		t.Fatal("the commit must change")
	}
}

func TestStashSaveApplyPopAndDrop(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	c := connect(t, dir)
	wantCode(t, c.Call("git_save_stash", args{}), contract.InvalidState)
	write(t, dir, "a.txt", "dirty\n")
	write(t, dir, "u.txt", "untracked\n")
	ok(t, c, "git_save_stash", args{"message": "wip", "include_untracked": true})
	if git(t, dir, "status", "--porcelain") != "" {
		t.Fatal("the tree must be clean after the stash")
	}
	ok(t, c, "git_apply_stash", args{})
	if !fileExists(filepath.Join(dir, "u.txt")) || git(t, dir, "stash", "list") == "" {
		t.Fatal("apply restores the changes and keeps the stash")
	}
	git(t, dir, "checkout", "-q", "--", "a.txt")
	git(t, dir, "clean", "-fdq")
	ok(t, c, "git_apply_stash", args{"pop": true})
	if git(t, dir, "stash", "list") != "" {
		t.Fatal("pop drops the stash")
	}
	git(t, dir, "stash", "push", "-q", "-u", "-m", "again")
	r := ok(t, c, "git_drop_stash", args{"stash": "stash@{0}"})
	if !strings.HasPrefix(field[string](t, r, "restore"), "git stash store ") {
		t.Fatalf("want a recovery command: %s", r.Data)
	}
	wantCode(t, c.Call("git_apply_stash", args{"stash": "stash@{5}"}), contract.ResourceNotFound)
}

func TestTagsCanBeCreatedAnnotatedAndDeleted(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	c := connect(t, dir)
	ok(t, c, "git_create_tag", args{"name": "v1", "message": "release"})
	wantCode(t, c.Call("git_create_tag", args{"name": "v1"}), contract.ResourceAlreadyExists)
	if git(t, dir, "cat-file", "-t", "v1") != "tag" {
		t.Fatal("want an annotated tag")
	}
	ok(t, c, "git_delete_tag", args{"name": "v1"})
	wantCode(t, c.Call("git_delete_tag", args{"name": "v1"}), contract.ResourceNotFound)
}

func TestWorktreeCanBeAddedInsideTheRootAndRemoved(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	c := connect(t, dir)
	ok(t, c, "git_add_worktree", args{"path": "trees/w1", "new_branch": "wt-branch"})
	if !fileExists(filepath.Join(dir, "trees", "w1", "a.txt")) {
		t.Fatal("the worktree must be checked out")
	}
	var d struct {
		Worktrees []struct{ Path, Branch string }
	}
	ok(t, c, "git_list_worktrees", args{}).DataInto(t, &d)
	if len(d.Worktrees) != 2 || d.Worktrees[1].Branch != "wt-branch" || d.Worktrees[1].Path != "trees/w1" {
		t.Fatalf("unexpected worktrees: %+v", d.Worktrees)
	}
	wantCode(t, c.Call("git_remove_worktree", args{"path": "."}), contract.InvalidState)
	write(t, filepath.Join(dir, "trees", "w1"), "dirty.txt", "x")
	wantCode(t, c.Call("git_remove_worktree", args{"path": "trees/w1"}), contract.InvalidState)
	wantCode(t, c.Call("git_remove_worktree", args{"path": "trees/w1", "force": true}), contract.AuthorizationRequired)
	ok(t, destructive(t, dir), "git_remove_worktree", args{"path": "trees/w1", "force": true})
	if fileExists(filepath.Join(dir, "trees", "w1")) {
		t.Fatal("the worktree directory must be gone")
	}
}

func TestWorktreeOutsideTheRootIsRejected(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	c := connect(t, dir)
	wantCode(t, c.Call("git_add_worktree", args{"path": "../escape", "new_branch": "e"}), contract.PathNotAllowed)
	wantCode(t, c.Call("git_add_worktree", args{"path": filepath.Join(t.TempDir(), "w"), "new_branch": "e"}), contract.PathNotAllowed)
}

func TestHookOutputOfASuccessfulCommitIsReturnedAsAWarning(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	write(t, dir, ".git/hooks/pre-commit", "#!/bin/sh\necho hook-ran >&2\ntouch \"$(git rev-parse --show-toplevel)/hook-marker\"\n")
	chmodExec(t, filepath.Join(dir, ".git/hooks/pre-commit"))
	write(t, dir, "x.txt", "x")
	git(t, dir, "add", "x.txt")
	r := ok(t, connect(t, dir), "git_create_commit", args{"message": "feat: x"})
	if !fileExists(filepath.Join(dir, "hook-marker")) || len(r.Warnings) != 1 || !strings.Contains(r.Warnings[0], "hook-ran") {
		t.Fatalf("hook must run and its output must come back: %+v", r.Warnings)
	}
}

func TestAHookThatRejectsTheCommitBlocksItWithItsOutput(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	write(t, dir, ".git/hooks/pre-commit", "#!/bin/sh\necho 'lint failed: no tabs' >&2\nexit 1\n")
	chmodExec(t, filepath.Join(dir, ".git/hooks/pre-commit"))
	write(t, dir, "x.txt", "x")
	git(t, dir, "add", "x.txt")
	r := connect(t, dir).Call("git_create_commit", args{"message": "feat: x"})
	wantCode(t, r, contract.GitCommandFailed)
	if !strings.Contains(r.Errors[0].Message, "lint failed: no tabs") || git(t, dir, "rev-list", "--count", "HEAD") != "1" {
		t.Fatalf("hook output must be in the error and no commit made: %+v", r.Errors)
	}
}

func TestRenamingABranchOntoAnExistingNameIsRefused(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	git(t, dir, "branch", "one")
	git(t, dir, "branch", "two")
	r := connect(t, dir).Call("git_rename_branch", args{"old_name": "one", "new_name": "two"})
	wantCode(t, r, contract.ResourceAlreadyExists)
	if got := git(t, dir, "branch", "--format=%(refname:short)"); got != "main\none\ntwo" {
		t.Fatalf("no branch may change: %q", got)
	}
}

func TestDroppingAStashThatDoesNotExistIsNotFound(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	c := connect(t, dir)
	wantCode(t, c.Call("git_drop_stash", args{"stash": "stash@{0}"}), contract.ResourceNotFound)
	write(t, dir, "a.txt", "dirty\n")
	git(t, dir, "stash", "push", "-q")
	wantCode(t, c.Call("git_drop_stash", args{"stash": "stash@{3}"}), contract.ResourceNotFound)
	if git(t, dir, "stash", "list") == "" {
		t.Fatal("the existing stash must stay")
	}
}

func TestSavingAStashWithPathsStashesOnlyThosePaths(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	commitFile(t, dir, "b.txt", "b\n", "feat: b")
	write(t, dir, "a.txt", "a edited\n")
	write(t, dir, "b.txt", "b edited\n")
	ok(t, connect(t, dir), "git_save_stash", args{"message": "only a", "paths": []string{"a.txt"}})
	if got := git(t, dir, "status", "--porcelain"); got != "M b.txt" {
		t.Fatalf("only b.txt may stay modified: %q", got)
	}
	if got := git(t, dir, "stash", "show", "--name-only", "stash@{0}"); got != "a.txt" {
		t.Fatalf("the stash holds only a.txt: %q", got)
	}
}

func TestCreateBranchAtAStartPointAndSwitchToIt(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	first := git(t, dir, "rev-parse", "HEAD")
	commitFile(t, dir, "b.txt", "b", "feat: b")
	c := connect(t, dir)
	r := ok(t, c, "git_create_branch", args{"name": "old", "start_point": first})
	if git(t, dir, "rev-parse", "old") != first || git(t, dir, "branch", "--show-current") != "main" {
		t.Fatalf("old must start at the first commit and main stay current: %s", r.Data)
	}
	ok(t, c, "git_create_branch", args{"name": "work", "start_point": "old", "switch": true})
	if git(t, dir, "branch", "--show-current") != "work" || git(t, dir, "rev-parse", "HEAD") != first {
		t.Fatal("work must be checked out at the start point")
	}
	wantCode(t, c.Call("git_create_branch", args{"name": "bad", "start_point": "no-such-rev"}), contract.ResourceNotFound)
}

func TestSwitchingWithDetachChecksOutACommitWithoutABranch(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	first := git(t, dir, "rev-parse", "HEAD")
	commitFile(t, dir, "b.txt", "b", "feat: b")
	git(t, dir, "tag", "v1", first)
	r := ok(t, connect(t, dir), "git_switch_branch", args{"name": "v1", "detach": true})
	if git(t, dir, "branch", "--show-current") != "" || git(t, dir, "rev-parse", "HEAD") != first {
		t.Fatalf("HEAD must be detached at v1: %s", r.Data)
	}
	if field[string](t, r, "branch") != "" {
		t.Fatalf("the result must report no branch: %s", r.Data)
	}
}

func TestAddingAWorktreeForAnExistingBranchAndDetached(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	git(t, dir, "branch", "existing")
	head := git(t, dir, "rev-parse", "HEAD")
	c := connect(t, dir)
	ok(t, c, "git_add_worktree", args{"path": "trees/e", "branch": "existing"})
	if got := git(t, filepath.Join(dir, "trees", "e"), "branch", "--show-current"); got != "existing" {
		t.Fatalf("the worktree must have the existing branch: %q", got)
	}
	// The branch is checked out now, so a second worktree for it is refused.
	r := c.Call("git_add_worktree", args{"path": "trees/again", "branch": "existing"})
	if r.Success || fileExists(filepath.Join(dir, "trees", "again")) {
		t.Fatalf("a branch checked out elsewhere must be refused: %+v", r)
	}
	ok(t, c, "git_add_worktree", args{"path": "trees/d", "start_point": head})
	var d struct {
		Worktrees []struct {
			Path     string
			Branch   string
			Detached bool
		}
	}
	ok(t, c, "git_list_worktrees", args{}).DataInto(t, &d)
	found := false
	for _, w := range d.Worktrees {
		found = found || w.Path == "trees/d" && w.Detached && w.Branch == ""
	}
	if !found {
		t.Fatalf("want a detached worktree at trees/d: %+v", d.Worktrees)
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
