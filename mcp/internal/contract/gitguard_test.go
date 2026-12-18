package contract_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/is-equal/nudge/mcp/internal/contract"
)

func TestNamesThatDisksTreatAsDotGitAreRecognized(t *testing.T) {
	for _, name := range []string{".git", ".GIT", ".Git", ".git.", ".git ", ".git. .", "git~1", "GIT~2", "git~12", ".git::$INDEX_ALLOCATION", ".git:stream"} {
		if !contract.IsGitName(name) {
			t.Errorf("%q must count as a .git name", name)
		}
	}
	for _, name := range []string{"git", ".gitignore", ".github", "git~", "git~a", "mygit~1", "a.git", ""} {
		if contract.IsGitName(name) {
			t.Errorf("%q must not count as a .git name", name)
		}
	}
}

func TestADirectoryWithHeadObjectsAndRefsLooksLikeAGitDirectory(t *testing.T) {
	dir := t.TempDir()
	if contract.LooksLikeGitDir(dir) {
		t.Fatal("an empty directory is not a git directory")
	}
	os.WriteFile(filepath.Join(dir, "HEAD"), []byte("ref: refs/heads/main\n"), 0o644)
	os.Mkdir(filepath.Join(dir, "objects"), 0o755)
	if contract.LooksLikeGitDir(dir) {
		t.Fatal("refs is missing")
	}
	os.Mkdir(filepath.Join(dir, "refs"), 0o755)
	if !contract.LooksLikeGitDir(dir) {
		t.Fatal("want a git directory")
	}
}

func TestADirectoryWithHeadAndACommondirFileLooksLikeAGitDirectory(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "HEAD"), []byte("ref: refs/heads/main\n"), 0o644)
	if contract.LooksLikeGitDir(dir) {
		t.Fatal("HEAD alone is not a git directory")
	}
	os.WriteFile(filepath.Join(dir, "commondir"), []byte("../x\n"), 0o644)
	if !contract.LooksLikeGitDir(dir) {
		t.Fatal("HEAD with commondir is a git directory for git")
	}
}
