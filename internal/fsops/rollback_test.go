package fsops_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/is-equal/nudge/internal/contract"
	"github.com/is-equal/nudge/internal/fsops"
	"github.com/is-equal/nudge/internal/mcptest"
)

// lock takes the write permission from a folder until the test ends. It skips the test where the
// permission does not stop a write.
func (e *env) lock(rel string) {
	e.t.Helper()
	lockDir(e.t, filepath.Join(e.root, rel))
}

func lockDir(t *testing.T, dir string) {
	t.Helper()
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("a folder without write permission does not stop this user")
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o755) })
}

func TestABatchThatMeetsAFolderWithoutWritePermissionIsRolledBack(t *testing.T) {
	t.Parallel()
	locked := ch("op", "edit", "path", "ro/b.txt", "edits", edits("two", "2"))
	for name, list := range map[string][]map[string]any{
		"the only change":                  {locked},
		"after a change that succeeded":    {ch("op", "edit", "path", "a.txt", "edits", edits("one", "1")), locked},
		"after a new file":                 {ch("op", "write", "path", "new/c.txt", "content", "c"), locked},
		"after a deleted file":             {ch("op", "delete", "path", "a.txt"), locked},
		"a new file in the folder":         {ch("op", "append", "path", "a.txt", "content", "x"), ch("op", "write", "path", "ro/new.txt", "content", "c")},
		"a symlink of the folder is saved": {ch("op", "delete", "path", "a.txt"), ch("op", "delete", "path", "ro/ln")},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.put("a.txt", "one\n")
			e.put("ro/b.txt", "two\n")
			e.link("ro/ln", "b.txt")
			before := snapshot(t, e.root)
			e.lock("ro")
			r, d := e.apply(changes(list...))
			if r.Success || len(r.Errors) != 1 || r.Errors[0].Code != contract.PermissionDenied || !d.RolledBack || d.BackupID != "" {
				t.Fatalf("want the original error, rolled_back and no backup_id: %+v %s", r.Errors, r.Data)
			}
			if after := snapshot(t, e.root); after != before {
				t.Fatalf("the files must be as before:\n%s\n---\n%s", before, after)
			}
			if left, _ := os.ReadDir(e.backupDir()); len(left) != 0 {
				t.Fatalf("a rolled back call keeps no backup: %v", left)
			}
		})
	}
}

func TestARollbackThatCannotPutAChangedFileBackSaysSoAndKeepsTheBackup(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(file string) error{
		"the content changed": func(file string) error { return os.WriteFile(file, []byte("two\n"), 0o644) },
		"the file is gone":    os.Remove,
		"the kind changed": func(file string) error {
			os.Remove(file)
			return os.Symlink("x", file)
		},
		"the mode changed": func(file string) error { return os.Chmod(file, 0o600) },
	} {
		t.Run(name, func(t *testing.T) {
			base, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(base, "root", "d")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(dir, "a.txt")
			writeFile(file, "one\n")
			os.Chmod(file, 0o644)
			cfg := mcptest.Config("filesystem-mcp", filepath.Join(base, "root"))
			cfg.StateDir = filepath.Join(base, "state")
			s, err := contract.NewServer(cfg, "test", mcptest.Discard)
			if err != nil {
				t.Fatal(err)
			}
			res, rolledBack, backup, err := fsops.RollbackForTest(s, "d/a.txt", func() {
				if err := change(file); err != nil {
					t.Fatal(err)
				}
				lockDir(t, dir)
			})
			if err != nil {
				t.Fatal(err)
			}
			if rolledBack || backup == "" || len(res.Errors) != 2 || res.Errors[1].Code != contract.InternalError || !strings.Contains(res.Errors[1].Message, backup) {
				t.Fatalf("want the original error and the failed rollback with its backup: rolled_back=%v backup=%q %+v", rolledBack, backup, res.Errors)
			}
		})
	}
}

func TestARestoreLeavesAFileThatIsAlreadyAsSavedInAFolderWithoutWritePermission(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "one\n")
	e.put("ro/b.txt", "two\n")
	id := e.backup("a.txt", "ro/b.txt")
	e.put("a.txt", "changed\n")
	e.lock("ro")
	r := e.c.Call("filesystem_restore_backup", map[string]any{"backup_id": id})
	if !r.Success || e.get("a.txt") != "one\n" || !strings.HasPrefix(r.Summary, "Restored 2 paths") {
		t.Fatalf("%s %+v", r.Summary, r.Errors)
	}
}

func TestAFolderThatARollbackMakesAgainHasItsPermissionBack(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no such permission bits")
	}
	e := newEnv(t, withConfig(allowDestructive))
	e.put("d/sub/a.txt", "one\n")
	e.put("b.txt", "two\n")
	for dir, mode := range map[string]os.FileMode{"d": 0o700, "d/sub": 0o750} {
		if err := os.Chmod(filepath.Join(e.root, dir), mode); err != nil {
			t.Fatal(err)
		}
	}
	r, d := e.apply(changes(ch("op", "delete", "path", "d", "recursive", true), ch("op", "edit", "path", "b.txt", "edits", edits("gone", "x"))))
	if r.Success || !d.RolledBack || e.get("d/sub/a.txt") != "one\n" {
		t.Fatalf("want a rollback: %+v %s", r.Errors, r.Data)
	}
	for dir, mode := range map[string]os.FileMode{"d": 0o700, "d/sub": 0o750} {
		if st, err := os.Stat(filepath.Join(e.root, dir)); err != nil || st.Mode().Perm() != mode {
			t.Errorf("%s: want %v, got %v %v", dir, mode, st.Mode().Perm(), err)
		}
	}
}

func TestARollbackThatCannotRemoveANewFileSaysSo(t *testing.T) {
	t.Parallel()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, "root", "d")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(filepath.Join(dir, "a.txt"), "one\n")
	cfg := mcptest.Config("filesystem-mcp", filepath.Join(base, "root"))
	cfg.StateDir = filepath.Join(base, "state")
	s, err := contract.NewServer(cfg, "test", mcptest.Discard)
	if err != nil {
		t.Fatal(err)
	}
	res, rolledBack, backup, err := fsops.RollbackForTest(s, "d", func() {
		writeFile(filepath.Join(dir, "extra.txt"), "x")
		lockDir(t, dir)
	})
	if err != nil {
		t.Fatal(err)
	}
	if rolledBack || backup == "" || len(res.Errors) != 2 {
		t.Fatalf("want a failed rollback with its backup: rolled_back=%v backup=%q %+v", rolledBack, backup, res.Errors)
	}
}
