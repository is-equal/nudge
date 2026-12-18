package gitops_test

import (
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
