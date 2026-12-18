//go:build unix

package fsops_test

import (
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/is-equal/nudge/mcp/internal/contract"
	"github.com/is-equal/nudge/mcp/internal/mcptest"
)

func TestAFifoIsRefusedByEveryToolThatReadsFilesInsteadOfBlocking(t *testing.T) {
	e := newEnv(t)
	e.put("other.txt", "x")
	if err := syscall.Mkfifo(filepath.Join(e.root, "pipe"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Each tool either refuses the pipe with UNSUPPORTED_CONTENT or leaves it out of its answer.
	want := map[string]contract.Code{"read": contract.UnsupportedContent, "diff": contract.UnsupportedContent,
		"edit": contract.UnsupportedContent, "backup": contract.UnsupportedContent, "metadata": "", "search": ""}
	calls := map[string]func() mcptest.Reply{
		"read": func() mcptest.Reply {
			return e.c.Call("filesystem_read_files", map[string]any{"items": []any{ch("path", "pipe")}})
		},
		"metadata": func() mcptest.Reply {
			return e.c.Call("filesystem_get_metadata", map[string]any{"paths": []any{"pipe"}, "include_sha256": true})
		},
		"search": func() mcptest.Reply {
			return e.c.Call("filesystem_search", map[string]any{"mode": "text", "query": "x"})
		},
		"diff": func() mcptest.Reply {
			return e.c.Call("filesystem_diff", map[string]any{"left": "pipe", "right": "other.txt", "detail": "patch"})
		},
		"edit": func() mcptest.Reply {
			r, _ := e.apply(changes(ch("op", "edit", "path", "pipe", "edits", edits("a", "b"))))
			return r
		},
		"backup": func() mcptest.Reply {
			return e.c.Call("filesystem_create_backup", map[string]any{"paths": []any{"pipe"}})
		},
	}
	for name, call := range calls {
		call := call
		done := make(chan mcptest.Reply, 1)
		go func() { done <- call() }()
		select {
		case r := <-done:
			switch code := want[name]; {
			case code != "" && (r.Success || !r.HasError(code)):
				t.Errorf("%s: want %s, got %+v", name, code, r.Errors)
			case code == "" && !r.Success:
				t.Errorf("%s: the pipe must be skipped, not an error: %+v", name, r.Errors)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s blocked on a FIFO", name)
		}
	}
}
