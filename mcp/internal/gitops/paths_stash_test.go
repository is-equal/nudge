package gitops_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/is-equal/nudge/mcp/internal/contract"
)

func TestCommitWithPathsCommitsExactlyThosePathsAndKeepsOtherStagedFiles(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	c := connect(t, dir)
	write(t, dir, "x.txt", "x\n")
	write(t, dir, "y.txt", "y\n")
	write(t, dir, "z.txt", "z\n")
	git(t, dir, "add", "z.txt")
	r := ok(t, c, "git_create_commit", args{"message": "feat: x and y", "paths": []string{"x.txt", "y.txt"}})
	if got := git(t, dir, "show", "--name-only", "--format=", "HEAD"); got != "x.txt\ny.txt" {
		t.Fatalf("commit has %q, want x.txt and y.txt", got)
	}
	if field[string](t, r, "sha") != git(t, dir, "rev-parse", "HEAD") {
		t.Fatal("wrong sha")
	}
	if got := git(t, dir, "diff", "--cached", "--name-only"); got != "z.txt" {
		t.Fatalf("staged after = %q, want z.txt untouched", got)
	}
}

func TestCommitWithPathsCommitsADeletionAndWorksInAnEmptyRepository(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	c := connect(t, dir)
	if err := os.Remove(filepath.Join(dir, "a.txt")); err != nil {
		t.Fatal(err)
	}
	ok(t, c, "git_create_commit", args{"message": "chore: drop a", "paths": []string{"a.txt"}})
	if git(t, dir, "ls-files") != "" {
		t.Fatal("a.txt must be deleted in the commit")
	}
	empty := newRepo(t)
	write(t, empty, "first.txt", "1\n")
	ok(t, connect(t, empty), "git_create_commit", args{"message": "feat: first", "paths": []string{"first.txt"}})
	if git(t, empty, "ls-files") != "first.txt" {
		t.Fatal("the first commit must have the file")
	}
}

func TestFailedCommitWithPathsLeavesTheIndexAsItWas(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	write(t, dir, ".git/hooks/pre-commit", "#!/bin/sh\necho no >&2\nexit 1\n")
	chmodExec(t, filepath.Join(dir, ".git", "hooks", "pre-commit"))
	write(t, dir, "keep.txt", "k\n")
	git(t, dir, "add", "keep.txt")
	before := git(t, dir, "ls-files", "--stage")
	write(t, dir, "new.txt", "n\n")
	write(t, dir, "a.txt", "changed\n")
	c := connect(t, dir)
	r := c.Call("git_create_commit", args{"message": "feat: n", "paths": []string{"new.txt", "a.txt"}})
	wantCode(t, r, contract.GitCommandFailed)
	if after := git(t, dir, "ls-files", "--stage"); after != before {
		t.Fatalf("index changed:\nbefore %s\nafter  %s", before, after)
	}
	// Nothing to commit for the given paths also leaves the index alone.
	os.Remove(filepath.Join(dir, ".git", "hooks", "pre-commit"))
	wantCode(t, c.Call("git_create_commit", args{"message": "feat: none", "paths": []string{"missing.txt"}}), contract.ResourceNotFound)
	if after := git(t, dir, "ls-files", "--stage"); after != before {
		t.Fatalf("index changed after a bad path:\nbefore %s\nafter  %s", before, after)
	}
}

func TestCommitPathsCannotClimbOut(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	wantCode(t, connect(t, dir).Call("git_create_commit", args{"message": "m", "paths": []string{"../x"}}), contract.PathNotAllowed)
}

func TestStashListNamesTheBranchAndApplyWarnsAcrossBranches(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	c := connect(t, dir)
	git(t, dir, "switch", "-q", "-c", "feat/x")
	write(t, dir, "a.txt", "wip\n")
	ok(t, c, "git_save_stash", args{"message": "wip on x"})
	git(t, dir, "switch", "-q", "main")
	write(t, dir, "a.txt", "main wip\n")
	git(t, dir, "stash", "push", "-q", "-m", "wip on main")

	var d struct {
		Stashes []struct{ Stash, Branch, Message string }
	}
	ok(t, c, "git_list_stashes", args{}).DataInto(t, &d)
	if len(d.Stashes) != 2 || d.Stashes[0].Branch != "main" || d.Stashes[1].Branch != "feat/x" {
		t.Fatalf("stashes = %+v", d.Stashes)
	}
	same := ok(t, c, "git_apply_stash", args{"stash": "stash@{0}", "pop": true})
	if len(same.Warnings) != 0 {
		t.Fatalf("same branch must not warn: %v", same.Warnings)
	}
	git(t, dir, "checkout", "-q", "--", "a.txt")
	other := ok(t, c, "git_apply_stash", args{"stash": "stash@{0}"})
	if len(other.Warnings) != 1 || !strings.Contains(other.Warnings[0], "feat/x") || !strings.Contains(other.Warnings[0], "main") {
		t.Fatalf("want one warning naming both branches, got %v", other.Warnings)
	}
}

func TestStashMadeInALinkedWorktreeIsListedAndWarnsInTheMainOne(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	c := connect(t, dir)
	ok(t, c, "git_add_worktree", args{"path": "wt", "new_branch": "side"})
	wt := filepath.Join(dir, "wt")
	write(t, wt, "a.txt", "from wt\n")
	ok(t, c, "git_save_stash", args{"repo": "wt", "message": "from worktree"})
	var d struct{ Stashes []struct{ Branch string } }
	ok(t, c, "git_list_stashes", args{}).DataInto(t, &d)
	if len(d.Stashes) != 1 || d.Stashes[0].Branch != "side" {
		t.Fatalf("stashes = %+v", d.Stashes)
	}
	r := ok(t, c, "git_apply_stash", args{})
	if len(r.Warnings) != 1 || !strings.Contains(r.Warnings[0], "side") {
		t.Fatalf("warnings = %v", r.Warnings)
	}
}

func TestPoppingAStashDropsTheStashThatWasAppliedEvenIfAnotherWasPushedAfterTheLookup(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	c := connect(t, dir)
	write(t, dir, "a.txt", "first\n")
	git(t, dir, "stash", "push", "-q", "-m", "first")
	write(t, dir, "a.txt", "second\n")
	git(t, dir, "stash", "push", "-q", "-m", "second")
	// stash@{1} is "first". Pop it: "second" must remain.
	ok(t, c, "git_apply_stash", args{"stash": "stash@{1}", "pop": true})
	list := git(t, dir, "stash", "list")
	if strings.Contains(list, "first") || !strings.Contains(list, "second") {
		t.Fatalf("stash list after the pop:\n%s", list)
	}
	if got := git(t, dir, "show", "HEAD:a.txt"); got != "one\ntwo\nthree" {
		t.Fatalf("HEAD changed: %q", got)
	}
}
