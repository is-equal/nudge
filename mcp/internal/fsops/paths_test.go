package fsops_test

import (
	"path/filepath"
	"testing"

	"github.com/is-equal/nudge/mcp/internal/contract"
)

func TestPathsOutsideTheRootAreRefused(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("ok.txt", "fine")
	for name, p := range map[string]string{
		"dot dot":          "../outside/secret.txt",
		"deep dot dot":     "a/../../outside/secret.txt",
		"absolute":         "/etc/passwd",
		"sibling prefix":   filepath.Join(e.base, "root_evil", "x.txt"),
		"outside absolute": filepath.Join(e.outside, "secret.txt"),
	} {
		r := e.c.Call("filesystem_read_files", map[string]any{"items": []any{ch("path", p)}})
		if r.Success || !r.HasError(contract.PathNotAllowed) {
			t.Errorf("%s: want PATH_NOT_ALLOWED, got %+v", name, r.Errors)
		}
	}
}

func TestPathWithANulByteIsRefused(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	r := e.c.Call("filesystem_read_files", map[string]any{"items": []any{ch("path", "a\x00b")}})
	if r.Success || !r.HasError(contract.InvalidPath) {
		t.Fatalf("want INVALID_PATH, got %+v", r.Errors)
	}
}

func TestSymlinkToAFileOutsideIsNotReadOrWritten(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	secret := filepath.Join(e.outside, "secret.txt")
	if err := writeFile(secret, "outside data"); err != nil {
		t.Fatal(err)
	}
	e.link("link.txt", secret)
	read := e.c.Call("filesystem_read_files", map[string]any{"items": []any{ch("path", "link.txt")}})
	if read.Success || !read.HasError(contract.PathNotAllowed) || containsText(read, "outside data") {
		t.Fatalf("read through the link must be refused: %+v", read.Errors)
	}
	r, _ := e.apply(changes(ch("op", "write", "path", "link.txt", "content", "overwritten")))
	if r.Success || !r.HasError(contract.InvalidState) {
		t.Fatalf("write through the link must fail with INVALID_STATE: %+v", r.Errors)
	}
	if got, _ := readFile(secret); got != "outside data" {
		t.Fatalf("outside file changed: %q", got)
	}
}

func TestSymlinkToADirectoryOutsideIsNotListedWrittenOrSearched(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	if err := writeFile(filepath.Join(e.outside, "hidden.txt"), "needle outside"); err != nil {
		t.Fatal(err)
	}
	e.link("door", e.outside)
	list := e.c.Call("filesystem_list_directory", map[string]any{"path": "door"})
	if list.Success || !list.HasError(contract.PathNotAllowed) {
		t.Fatalf("listing through the link must be refused: %+v", list.Errors)
	}
	root := decode[struct {
		Entries []struct{ Path, Type, Target string } `json:"entries"`
	}](t, e.c.Call("filesystem_list_directory", map[string]any{}))
	if len(root.Entries) != 1 || root.Entries[0].Type != "symlink" || root.Entries[0].Target != e.outside {
		t.Fatalf("the link must be listed as a symlink with its target: %+v", root.Entries)
	}
	search := decode[struct {
		Matches []any `json:"matches"`
	}](t, e.c.Call("filesystem_search", map[string]any{"mode": "text", "query": "needle", "output_mode": "content"}))
	if len(search.Matches) != 0 {
		t.Fatalf("search followed the link: %+v", search.Matches)
	}
	r, _ := e.apply(changes(ch("op", "write", "path", "door/new.txt", "content", "x")))
	if r.Success || !r.HasError(contract.PathNotAllowed) {
		t.Fatalf("write through the directory link must be refused: %+v", r.Errors)
	}
	if _, err := readFile(filepath.Join(e.outside, "new.txt")); err == nil {
		t.Fatal("a file was created outside the root")
	}
}

func TestSymlinkInsideTheRootCanBeRead(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("real.txt", "inside\n")
	e.link("alias.txt", "real.txt")
	r := e.c.Call("filesystem_read_files", map[string]any{"items": []any{ch("path", "alias.txt")}})
	if !r.Success || !containsText(r, "inside") {
		t.Fatalf("want the content through the link, got %+v", r.Errors)
	}
}
