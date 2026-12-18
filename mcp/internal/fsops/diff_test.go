package fsops_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/is-equal/nudge/mcp/internal/contract"
)

func TestDiffOfTwoFilesShowsAUnifiedDiffOnlyForDetailPatch(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "one\ntwo\n")
	e.put("b.txt", "one\n2\n")
	d := decode[struct {
		Identical bool   `json:"identical"`
		Diff      string `json:"diff"`
	}](t, e.c.Call("filesystem_diff", map[string]any{"left": "a.txt", "right": "b.txt", "detail": "patch"}))
	if d.Identical || !strings.Contains(d.Diff, "-two") || !strings.Contains(d.Diff, "+2") {
		t.Fatalf("got %+v", d)
	}
	d = decode[struct {
		Identical bool   `json:"identical"`
		Diff      string `json:"diff"`
	}](t, e.c.Call("filesystem_diff", map[string]any{"left": "a.txt", "right": "b.txt"}))
	if d.Identical || d.Diff != "" {
		t.Fatalf("detail files must not return the diff: %+v", d)
	}
}

func TestDiffOfTwoDirectoriesListsAddedRemovedAndChangedFiles(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("l/same.txt", "s")
	e.put("l/gone.txt", "g")
	e.put("l/diff.txt", "1\n")
	e.put("r/same.txt", "s")
	e.put("r/new.txt", "n")
	e.put("r/diff.txt", "2\n")
	r := e.c.Call("filesystem_diff", map[string]any{"left": "l", "right": "r", "detail": "patch"})
	d := decode[struct {
		Added, Removed, Changed []string
		Diffs                   []struct{ Path, Diff string }
	}](t, r)
	if !r.Success || !equal(d.Added, []string{"new.txt"}) || !equal(d.Removed, []string{"gone.txt"}) || !equal(d.Changed, []string{"diff.txt"}) || len(d.Diffs) != 1 {
		t.Fatalf("got %+v %s", d, r.Data)
	}
}

func TestDiffRefusesAPathOutsideTheRoot(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "a")
	if r := e.c.Call("filesystem_diff", map[string]any{"left": "a.txt", "right": "../outside/x"}); r.Success || !r.HasError(contract.PathNotAllowed) {
		t.Fatalf("want PATH_NOT_ALLOWED: %+v", r.Errors)
	}
}

func TestAnOverwrittenFileKeepsItsModeAndNoTempFileStaysBehind(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	p := e.put("run.sh", "#!/bin/sh\n")
	if err := os.Chmod(p, 0o755); err != nil {
		t.Fatal(err)
	}
	if r, _ := e.apply(changes(ch("op", "write", "path", "run.sh", "content", "#!/bin/sh\necho hi\n", "expected_sha256", sum("#!/bin/sh\n")), ch("op", "write", "path", "fresh.txt", "content", "x"))); !r.Success {
		t.Fatalf("%+v", r.Errors)
	}
	if st, _ := os.Stat(p); st.Mode().Perm() != 0o755 {
		t.Fatalf("mode changed to %v", st.Mode().Perm())
	}
	if st, _ := os.Stat(filepath.Join(e.root, "fresh.txt")); st.Mode().Perm() != 0o644 {
		t.Fatalf("a new file must be 0644, got %v", st.Mode().Perm())
	}
	entries, _ := os.ReadDir(e.root)
	for _, en := range entries {
		if strings.Contains(en.Name(), "nudge-tmp") {
			t.Fatalf("temp file left behind: %s", en.Name())
		}
	}
}

func TestDiffDoesNotReportAnUnreadableDirectoryAsRemoved(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root can read everything")
	}
	e := newEnv(t)
	e.put("l/locked/f.txt", "x")
	e.put("l/same.txt", "s")
	e.put("r/locked/f.txt", "x")
	e.put("r/same.txt", "s")
	locked := filepath.Join(e.root, "l", "locked")
	os.Chmod(locked, 0)
	t.Cleanup(func() { os.Chmod(locked, 0o755) })
	r := e.c.Call("filesystem_diff", map[string]any{"left": "l", "right": "r"})
	if r.Success || !r.HasError(contract.PermissionDenied) || strings.Contains(string(r.Data), "locked/f.txt") {
		t.Fatalf("an unreadable side must be an error, not a removal: %s %+v", r.Data, r.Errors)
	}
}
