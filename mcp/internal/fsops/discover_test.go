package fsops_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/is-equal/nudge/mcp/internal/contract"
	"github.com/is-equal/nudge/mcp/internal/fsops"
	"github.com/is-equal/nudge/mcp/internal/mcptest"
)

// A plugin starts the server without --root, and the first call binds the folder the client
// offers. Reads, writes and backups then work as with --root.
func TestAServerWithoutRootServesTheFolderTheClientOffers(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root, state := filepath.Join(base, "project"), filepath.Join(base, "state")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("start\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := mcptest.Config("filesystem-mcp")
	cfg.StateDir = state
	s, err := contract.NewServer(cfg, "test", mcptest.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if err := fsops.Register(s, fsops.Options{}); err != nil {
		t.Fatal(err)
	}
	c := mcptest.ConnectWith(t, s, mcptest.ClientOptions{Roots: []string{root}})
	r := c.Call("filesystem_read_files", map[string]any{"items": []any{ch("path", "a.txt")}})
	if !r.Success {
		t.Fatalf("read: %+v", r)
	}
	r = c.Call("filesystem_apply_changes", changes(ch("op", "write", "path", "a.txt", "content", "end\n", "expected_sha256", sum("start\n"))))
	if !r.Success {
		t.Fatalf("apply: %+v", r)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "a.txt")); string(got) != "end\n" {
		t.Fatalf("want the write in the offered folder, got %q", got)
	}
	if r := c.Call("filesystem_list_backups", map[string]any{}); !r.Success {
		t.Fatalf("list backups: %+v", r)
	}
}

// The state dir must stay outside the roots even when they come from the client.
func TestAClientFolderThatHoldsTheStateDirIsRefused(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := mcptest.Config("filesystem-mcp")
	cfg.StateDir = filepath.Join(base, "state")
	s, err := contract.NewServer(cfg, "test", mcptest.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if err := fsops.Register(s, fsops.Options{}); err != nil {
		t.Fatal(err)
	}
	c := mcptest.ConnectWith(t, s, mcptest.ClientOptions{Roots: []string{base}})
	r := c.Call("filesystem_list_directory", map[string]any{})
	if r.Success || !r.HasError(contract.InvalidArgument) {
		t.Fatalf("want INVALID_ARGUMENT for a root that holds the state dir, got %+v", r)
	}
}
