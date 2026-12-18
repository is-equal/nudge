package fsops_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/is-equal/nudge/mcp/internal/contract"
	"github.com/is-equal/nudge/mcp/internal/fsops"
)

func TestWriteWithMustNotExistFailsOnAnExistingFileAndKeepsIt(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "keep")
	r, d := e.apply(changes(ch("op", "write", "path", "a.txt", "content", "new", "must_not_exist", true)))
	if r.Success || !r.HasError(contract.ResourceAlreadyExists) || e.get("a.txt") != "keep" {
		t.Fatalf("want RESOURCE_ALREADY_EXISTS: %+v", r.Errors)
	}
	if len(d.Results) != 1 || d.Results[0].ErrorCode != contract.ResourceAlreadyExists {
		t.Fatalf("the item must carry the code: %+v", d.Results)
	}
	if r, _ := e.apply(changes(ch("op", "write", "path", "b.txt", "content", "new", "must_not_exist", true))); !r.Success || e.get("b.txt") != "new" {
		t.Fatalf("must_not_exist on a new file must pass: %+v", r.Errors)
	}
}

func TestMoreChangesThanMaxBatchAreRefusedWithLimitExceeded(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withOptions(fsops.Options{MaxBatch: 2}))
	r, _ := e.apply(changes(ch("op", "mkdir", "path", "a"), ch("op", "mkdir", "path", "b"), ch("op", "mkdir", "path", "c")))
	if r.Success || !r.HasError(contract.LimitExceeded) || e.exists("a") {
		t.Fatalf("want LIMIT_EXCEEDED and no change: %+v", r.Errors)
	}
	if r, _ := e.apply(changes(ch("op", "mkdir", "path", "a"), ch("op", "mkdir", "path", "b"))); !r.Success {
		t.Fatalf("a batch of exactly max-batch must pass: %+v", r.Errors)
	}
}

func TestWriteOverMaxFileBytesIsRefusedWithLimitExceeded(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withOptions(fsops.Options{MaxFileBytes: 10}))
	r, _ := e.apply(changes(ch("op", "write", "path", "a.txt", "content", "12345678901")))
	if r.Success || !r.HasError(contract.LimitExceeded) || e.exists("a.txt") {
		t.Fatalf("want LIMIT_EXCEEDED and no file: %+v", r.Errors)
	}
	if r, _ := e.apply(changes(ch("op", "write", "path", "a.txt", "content", "1234567890"))); !r.Success {
		t.Fatalf("content of exactly max-file-bytes must pass: %+v", r.Errors)
	}
}

func TestEditOfABinaryFileIsRefusedWithUnsupportedContent(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("blob.bin", "ab\x00cd")
	r, _ := e.apply(changes(ch("op", "edit", "path", "blob.bin", "edits", edits("ab", "xy"))))
	if r.Success || !r.HasError(contract.UnsupportedContent) || e.get("blob.bin") != "ab\x00cd" {
		t.Fatalf("want UNSUPPORTED_CONTENT and an unchanged file: %+v", r.Errors)
	}
}

func TestDiffOfIdenticalFilesSaysIdenticalWithBothHashes(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "same\n")
	e.put("b.txt", "same\n")
	r := e.c.Call("filesystem_diff", map[string]any{"left": "a.txt", "right": "b.txt", "detail": "patch"})
	d := decode[struct {
		Kind      string `json:"kind"`
		Identical bool   `json:"identical"`
		LeftSHA   string `json:"left_sha256"`
		RightSHA  string `json:"right_sha256"`
		Diff      string `json:"diff"`
		Truncated bool   `json:"truncated"`
	}](t, r)
	if !r.Success || d.Kind != "file" || !d.Identical || d.LeftSHA != sum("same\n") || d.RightSHA != sum("same\n") || d.Diff != "" {
		t.Fatalf("want identical files with no diff: %+v %s", r.Errors, r.Data)
	}
}

func TestMetadataOfADirectoryAndOfASymlinkGivesTheirTypeAndTarget(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("real.txt", "r")
	dir := filepath.Join(e.root, "sub")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	e.link("ln", "real.txt")
	r := e.c.Call("filesystem_get_metadata", map[string]any{"paths": []any{"sub", "ln"}, "include_sha256": true})
	d := decode[struct {
		Items []struct {
			Path          string `json:"path"`
			Exists        bool   `json:"exists"`
			Type          string `json:"type"`
			Mode          string `json:"mode"`
			SymlinkTarget string `json:"symlink_target"`
			SHA256        string `json:"sha256"`
		} `json:"items"`
	}](t, r)
	if !r.Success || len(d.Items) != 2 {
		t.Fatalf("%+v %s", r.Errors, r.Data)
	}
	if got := d.Items[0]; !got.Exists || got.Type != "dir" || got.Mode != "0755" || got.SHA256 != "" || got.Path != "sub" {
		t.Errorf("directory: %+v", got)
	}
	if got := d.Items[1]; !got.Exists || got.Type != "symlink" || got.SymlinkTarget != "real.txt" || got.SHA256 != "" {
		t.Errorf("symlink: %+v", got)
	}
}

func TestListingADirectoryThatDoesNotExistFailsWithResourceNotFound(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	r := e.c.Call("filesystem_list_directory", map[string]any{"path": "nope"})
	if r.Success || !r.HasError(contract.ResourceNotFound) || r.Errors[0].Target != "nope" {
		t.Fatalf("want RESOURCE_NOT_FOUND on nope: %+v", r.Errors)
	}
	e.put("f.txt", "x")
	r = e.c.Call("filesystem_list_directory", map[string]any{"path": "f.txt"})
	if r.Success || !r.HasError(contract.InvalidState) || !strings.Contains(r.Summary, "list") {
		t.Fatalf("a file is not a directory: %+v", r.Errors)
	}
}

func TestMoreItemsThanMaxBatchInAReadAreRefusedWithLimitExceeded(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withOptions(fsops.Options{MaxBatch: 2}))
	e.put("a.txt", "a")
	r := e.c.Call("filesystem_read_files", map[string]any{"items": []any{ch("path", "a.txt"), ch("path", "a.txt"), ch("path", "a.txt")}})
	if r.Success || !r.HasError(contract.LimitExceeded) {
		t.Fatalf("want LIMIT_EXCEEDED: %+v", r.Errors)
	}
	m := e.c.Call("filesystem_get_metadata", map[string]any{"paths": []any{"a.txt", "a.txt", "a.txt"}})
	if m.Success || !m.HasError(contract.LimitExceeded) {
		t.Fatalf("want LIMIT_EXCEEDED: %+v", m.Errors)
	}
}
