package gitops

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/is-equal/nudge/mcp/internal/contract"
	"github.com/is-equal/nudge/mcp/internal/mcptest"
)

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
}

func newRepo(t *testing.T, dir string, more ...string) {
	t.Helper()
	gitIn(t, filepath.Dir(dir), append([]string{"init", "-q"}, append(more, dir)...)...)
	gitIn(t, dir, "commit", "-q", "--allow-empty", "-m", "init")
}

// The lock key is the same from every path into one repository: a submodule and its superproject,
// a --separate-git-dir repository and its linked worktree, and a path through a symbolic link.
// Two separate repositories have different keys.
func TestTheLockKeyIsTheSameFromEveryPathIntoOneRepository(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	srv, err := contract.NewServer(mcptest.Config("git-mcp", root), "test", &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	s := &service{srv: srv}
	key := func(path string) string {
		t.Helper()
		r, e := s.openRepo(context.Background(), path)
		if e != nil {
			t.Fatalf("open %s: %v", path, e.Message)
		}
		return s.lockKey(context.Background(), r)
	}

	super, upstream := filepath.Join(root, "super"), filepath.Join(root, "upstream")
	newRepo(t, super)
	newRepo(t, upstream)
	gitIn(t, super, "-c", "protocol.file.allow=always", "submodule", "add", "-q", upstream, "sm")
	gitIn(t, super, "commit", "-q", "-m", "chore: add sm")
	nested := filepath.Join(super, "sm", "deeper")
	gitIn(t, filepath.Join(super, "sm"), "-c", "protocol.file.allow=always", "submodule", "add", "-q", upstream, "deeper")

	sep := filepath.Join(root, "sep")
	newRepo(t, sep, "--separate-git-dir", filepath.Join(root, "sep-git"))
	gitIn(t, sep, "worktree", "add", "-q", "-b", "w", filepath.Join(root, "sep-wt"))

	if err := os.Symlink(super, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}

	same := map[string][]string{
		"submodule":        {super, filepath.Join(super, "sm"), nested, filepath.Join(root, "link", "sm")},
		"separate git dir": {sep, filepath.Join(root, "sep-wt")},
		"symbolic link":    {super, filepath.Join(root, "link")},
	}
	for name, paths := range same {
		want := key(paths[0])
		for _, p := range paths[1:] {
			if got := key(p); got != want {
				t.Errorf("%s: key of %s = %s, want %s as for %s", name, p, got, want, paths[0])
			}
		}
	}
	if key(super) == key(sep) || key(super) == key(upstream) {
		t.Error("two repositories share a key")
	}
}

// A lock file that is a symbolic link is refused, so a link planted in the lock folder cannot
// make git-mcp create or lock a file elsewhere.
func TestALockFileThatIsASymbolicLinkIsRefused(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.Symlink(target, filepath.Join(dir, "k.lock")); err != nil {
		t.Fatal(err)
	}
	if _, err := lockFileHandle(context.Background(), filepath.Join(dir, "k.lock")); err == nil || !strings.Contains(err.Error(), "symbolic link") {
		t.Fatalf("want a refusal, got %v", err)
	}
	if _, err := os.Lstat(target); err == nil {
		t.Fatal("the link's target was created")
	}
}
