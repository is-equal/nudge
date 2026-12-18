package fsops_test

import (
	"os"
	"path/filepath"
	"testing"
)

type listData struct {
	Entries []struct {
		Path string `json:"path"`
		Type string `json:"type"`
		Size int    `json:"size"`
	} `json:"entries"`
	Truncated  bool   `json:"truncated"`
	NextCursor string `json:"next_cursor"`
}

func paths(d listData) []string {
	var out []string
	for _, e := range d.Entries {
		out = append(out, e.Path)
	}
	return out
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestListShowsOneLevelByDefaultAndSkipsGitAndNodeModules(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "a")
	e.put("sub/b.txt", "b")
	e.put(".git/config", "x")
	e.put("node_modules/m/index.js", "x")
	d := decode[listData](t, e.c.Call("filesystem_list_directory", map[string]any{}))
	if want := []string{"a.txt", "sub"}; !equal(paths(d), want) {
		t.Fatalf("want %v, got %v", want, paths(d))
	}
}

func TestListDepthPatternAndTypesFilterTheEntries(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.go", "a")
	e.put("sub/b.go", "b")
	e.put("sub/deep/c.go", "c")
	e.put("sub/readme.md", "r")
	d := decode[listData](t, e.c.Call("filesystem_list_directory", map[string]any{"depth": 2, "pattern": "*.go", "types": []any{"file"}}))
	if want := []string{"a.go", "sub/b.go"}; !equal(paths(d), want) {
		t.Fatalf("want %v, got %v", want, paths(d))
	}
	d = decode[listData](t, e.c.Call("filesystem_list_directory", map[string]any{"depth": 3, "types": []any{"dir"}}))
	if want := []string{"sub", "sub/deep"}; !equal(paths(d), want) {
		t.Fatalf("want %v, got %v", want, paths(d))
	}
}

func TestListPagesWithACursorWithoutRepeatingEntries(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, n := range []string{"a", "b", "c", "d", "e"} {
		e.put(n+".txt", n)
	}
	var got []string
	cursor := ""
	for i := 0; i < 5; i++ {
		args := map[string]any{"limit": 2}
		if cursor != "" {
			args["cursor"] = cursor
		}
		d := decode[listData](t, e.c.Call("filesystem_list_directory", args))
		got = append(got, paths(d)...)
		if !d.Truncated {
			break
		}
		cursor = d.NextCursor
	}
	if want := []string{"a.txt", "b.txt", "c.txt", "d.txt", "e.txt"}; !equal(got, want) {
		t.Fatalf("want %v, got %v", want, got)
	}
}

func TestMetadataReportsAMissingPathAsNotExistingInsteadOfAnError(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "abc")
	r := e.c.Call("filesystem_get_metadata", map[string]any{"paths": []any{"a.txt", "missing.txt"}, "include_sha256": true})
	d := decode[struct {
		Items []struct {
			Exists bool   `json:"exists"`
			Type   string `json:"type"`
			Size   int    `json:"size"`
			Mode   string `json:"mode"`
			SHA256 string `json:"sha256"`
		} `json:"items"`
	}](t, r)
	if !r.Success || !d.Items[0].Exists || d.Items[0].Type != "file" || d.Items[0].Size != 3 || d.Items[0].Mode != "0644" || d.Items[0].SHA256 != sum("abc") {
		t.Fatalf("unexpected metadata: %+v", d.Items[0])
	}
	if d.Items[1].Exists {
		t.Fatalf("a missing path must have exists false: %+v", d.Items[1])
	}
}

func TestUnreadableEntriesAreReportedAsWarnings(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root can read everything")
	}
	e := newEnv(t)
	e.put("ok.txt", "x")
	e.put("locked/f.txt", "x")
	locked := filepath.Join(e.root, "locked")
	os.Chmod(locked, 0)
	t.Cleanup(func() { os.Chmod(locked, 0o755) })
	l := e.c.Call("filesystem_list_directory", map[string]any{"depth": 2})
	s := e.c.Call("filesystem_search", map[string]any{"mode": "text", "query": "x"})
	if len(l.Warnings) == 0 || len(s.Warnings) == 0 {
		t.Fatalf("want warnings: list=%v search=%v", l.Warnings, s.Warnings)
	}
}
