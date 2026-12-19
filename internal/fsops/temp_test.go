package fsops_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/is-equal/nudge/internal/contract"
)

// tempEnv is a server whose system temp folder is base/tmp, reached through the link base/tmplink,
// as /tmp is a link to /private/tmp on macOS.
func tempEnv(t *testing.T, tweaks ...func(*contract.Config)) (*env, string, string) {
	t.Helper()
	var tmp, link string
	e := newEnv(t, withConfig(func(c *contract.Config) {
		base := filepath.Dir(c.Roots[0])
		tmp, link = filepath.Join(base, "tmp"), filepath.Join(base, "tmplink")
		if err := os.Mkdir(tmp, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(tmp, link); err != nil {
			t.Fatal(err)
		}
		c.TempDirs = []string{link}
		for _, tw := range tweaks {
			tw(c)
		}
	}))
	return e, tmp, link
}

func TestTheTempFolderIsReadAndChangedByAbsolutePathWithABackup(t *testing.T) {
	t.Parallel()
	e, tmp, link := tempEnv(t)
	note := filepath.Join(link, "scratch", "note.md")
	r, _ := e.apply(changes(ch("op", "write", "path", note, "content", "one\n")))
	if !r.Success {
		t.Fatalf("a write in the temp folder must pass: %+v", r.Errors)
	}
	d, ok := read(e, ch("path", note))
	if !ok || d.Files[0].Content != "one\n" || d.Files[0].Path != filepath.Join(tmp, "scratch", "note.md") {
		t.Fatalf("want the content at its real absolute path: %+v", d)
	}
	r, a := e.apply(changes(ch("op", "edit", "path", note, "edits", edits("one", "two"), "expected_sha256", sum("one\n"))))
	if !r.Success || a.BackupID == "" {
		t.Fatalf("an edit in the temp folder must pass with a backup: %+v", r.Errors)
	}
	if rr := e.c.Call("filesystem_restore_backup", map[string]any{"backup_id": a.BackupID}); !rr.Success {
		t.Fatalf("the backup must restore: %+v", rr.Errors)
	}
	if got, _ := readFile(filepath.Join(tmp, "scratch", "note.md")); got != "one\n" {
		t.Fatalf("restore: got %q", got)
	}
	s, ok := search(e, map[string]any{"mode": "text", "query": "one", "path": link})
	if !ok || len(s.Files) != 1 || s.Files[0] != filepath.Join(tmp, "scratch", "note.md") {
		t.Fatalf("a search of the temp folder must find the note: %+v", s)
	}
}

func TestARelativePathAlwaysMeansTheProject(t *testing.T) {
	t.Parallel()
	e, tmp, _ := tempEnv(t)
	r, _ := e.apply(changes(ch("op", "write", "path", "note.md", "content", "x")))
	if !r.Success || e.get("note.md") != "x" {
		t.Fatalf("a relative path must land in the project: %+v", r.Errors)
	}
	if _, err := os.Stat(filepath.Join(tmp, "note.md")); err == nil {
		t.Fatal("a relative path must never land in the temp folder")
	}
	d, ok := read(e, ch("path", "note.md"))
	if !ok || d.Files[0].Path != "note.md" {
		t.Fatalf("a project path is still shown relative: %+v", d)
	}
}

func TestANudgeYamlInTheTempFolderDecidesNothing(t *testing.T) {
	t.Parallel()
	e, tmp, _ := tempEnv(t)
	if err := writeFile(filepath.Join(tmp, "nudge.yaml"), "secret_files: [unclosed\n"); err != nil {
		t.Fatal(err)
	}
	if err := writeFile(filepath.Join(tmp, "a.txt"), "temp"); err != nil {
		t.Fatal(err)
	}
	if d, ok := read(e, ch("path", filepath.Join(tmp, "a.txt"))); !ok || d.Files[0].Content != "temp" {
		t.Fatalf("a nudge.yaml in the temp folder must not block it: %+v", d)
	}
}

func TestATempFolderThatHoldsTheProjectOrTheStateDirIsNotOpened(t *testing.T) {
	t.Parallel()
	holdsProject := func(c *contract.Config) { c.TempDirs = []string{filepath.Dir(c.Roots[0])} }
	holdsState := func(c *contract.Config) {
		c.StateDir = filepath.Join(c.TempDirs[0], "state")
	}
	for name, tw := range map[string]func(*contract.Config){"holds the project": holdsProject, "holds the state dir": holdsState} {
		e, tmp, _ := tempEnv(t, tw)
		for _, p := range []string{filepath.Join(e.outside, "x.txt"), filepath.Join(tmp, "x.txt")} {
			r := e.c.Call("filesystem_read_files", map[string]any{"items": []any{ch("path", p)}})
			if !r.HasError(contract.PathNotAllowed) {
				t.Errorf("%s: %s: want PATH_NOT_ALLOWED: %+v", name, p, r.Errors)
			}
		}
	}
}

func TestARefusalNamesTheTempFolders(t *testing.T) {
	t.Parallel()
	e, tmp, _ := tempEnv(t)
	r := e.c.Call("filesystem_read_files", map[string]any{"items": []any{ch("path", filepath.Join(e.outside, "x.txt"))}})
	want := "path is outside the allowed roots: " + e.root + ", and the temp folders: " + tmp
	if got := message(t, r.Errors, contract.PathNotAllowed); len(got) < len(want) || got[:len(want)] != want {
		t.Fatalf("got  %q\nwant prefix %q", got, want)
	}
}
