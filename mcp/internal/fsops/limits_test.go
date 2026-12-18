package fsops_test

import (
	"strings"
	"testing"

	"github.com/is-equal/nudge/mcp/internal/contract"
	"github.com/is-equal/nudge/mcp/internal/fsops"
)

func TestLimitMessagesNameTheLimitItsValueAndTheFlag(t *testing.T) {
	e := newEnv(t, withOptions(fsops.Options{MaxBatch: 2, MaxFileBytes: 10}))
	e.put("big.txt", strings.Repeat("x", 50))
	check := func(name string, r interface {
		HasError(contract.Code) bool
	}, msg string, want ...string) {
		t.Helper()
		if !r.HasError(contract.LimitExceeded) {
			t.Fatalf("%s: want LIMIT_EXCEEDED, got %q", name, msg)
		}
		for _, w := range want {
			if !strings.Contains(msg, w) {
				t.Errorf("%s: the message must contain %q: %s", name, w, msg)
			}
		}
	}
	r, _ := e.apply(changes(ch("op", "mkdir", "path", "a"), ch("op", "mkdir", "path", "b"), ch("op", "mkdir", "path", "c")))
	check("batch", r, r.Errors[0].Message, "--max-batch", "3", "2", "split")

	r, _ = e.apply(changes(ch("op", "write", "path", "n.txt", "content", strings.Repeat("y", 20))))
	check("write size", r, r.Errors[0].Message, "--max-file-bytes", "20", "10")

	r = e.c.Call("filesystem_read_files", map[string]any{"items": []any{map[string]any{"path": "big.txt"}}})
	check("read size", r, r.Errors[0].Message, "--max-file-bytes", "50", "10", "start_line")

	r, _ = e.apply(changes(ch("op", "edit", "path", "big.txt", "edits", edits("x", "z", true))))
	check("edit target size", r, r.Errors[0].Message, "--max-file-bytes")
}
