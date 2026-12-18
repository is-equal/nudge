package fsops_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/is-equal/nudge/mcp/internal/contract"
	"github.com/is-equal/nudge/mcp/internal/fsops"
	"github.com/is-equal/nudge/mcp/internal/mcptest"
)

func TestAChangeWaitsForTheProjectLockAndTimesOutInsteadOfHanging(t *testing.T) {
	e := newEnv(t, withConfig(func(c *contract.Config) { c.Timeout = 300 * time.Millisecond }))
	e.put("a.txt", "one\n")
	release := e.holdProjectLock()
	start := time.Now()
	r, _ := e.apply(changes(ch("op", "write", "path", "a.txt", "content", "two\n", "expected_sha256", sum("one\n"))))
	if r.Success || !r.HasError(contract.OperationTimeout) || e.get("a.txt") != "one\n" || time.Since(start) > 5*time.Second {
		t.Fatalf("want OPERATION_TIMEOUT and no change: %+v", r.Errors)
	}
	if !strings.Contains(r.Errors[0].Message, "nothing was changed") {
		t.Fatalf("the error must say that nothing was changed: %+v", r.Errors)
	}
	release()
	if r, _ := e.apply(changes(ch("op", "write", "path", "a.txt", "content", "two\n", "expected_sha256", sum("one\n")))); !r.Success {
		t.Fatalf("after the lock is free the change must work: %+v", r.Errors)
	}
}

func TestRestoreAlsoWaitsForTheProjectLock(t *testing.T) {
	e := newEnv(t, withConfig(func(c *contract.Config) { c.Timeout = 300 * time.Millisecond }))
	e.put("a.txt", "one\n")
	_, d := e.apply(changes(ch("op", "write", "path", "a.txt", "content", "two\n", "expected_sha256", sum("one\n"))))
	release := e.holdProjectLock()
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	r := e.c.CallContext(ctx, "filesystem_restore_backup", map[string]any{"backup_id": d.BackupID})
	if r.Success || !r.HasError(contract.OperationTimeout) || e.get("a.txt") != "two\n" {
		t.Fatalf("want OPERATION_TIMEOUT: %+v", r.Errors)
	}
}

func TestACallWaitsForTheLockOfTheFolderItWritesInEvenWhenTheRootIsNestedInAnotherRoot(t *testing.T) {
	e := newEnv(t)
	sub := filepath.Join(e.root, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeFile(filepath.Join(sub, "f"), "one\n"); err != nil {
		t.Fatal(err)
	}
	release, err := fsops.HoldWriter(sub, filepath.Join(sub, "f"), false, "")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	cfg := mcptest.Config("filesystem-mcp", sub)
	cfg.StateDir, cfg.Timeout = filepath.Join(e.base, "state2"), 300*time.Millisecond
	s, err := contract.NewServer(cfg, "t", mcptest.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if err := fsops.Register(s, fsops.Options{}); err != nil {
		t.Fatal(err)
	}
	r := mcptest.Connect(t, s).Call("filesystem_apply_changes", changes(ch("op", "write", "path", "f", "content", "two\n", "expected_sha256", sum("one\n"))))
	if r.Success || !r.HasError(contract.OperationTimeout) {
		t.Fatalf("want OPERATION_TIMEOUT while the folder is locked: %+v", r.Errors)
	}
}

func TestTheSameRootGivenTwiceDoesNotDeadlockTheWrites(t *testing.T) {
	e := newEnv(t)
	upper := filepath.Join(e.base, "ROOT")
	if _, err := os.Stat(upper); err != nil {
		t.Skip("case-sensitive disk: the same folder has one name only")
	}
	cfg := mcptest.Config("filesystem-mcp", e.root, upper)
	cfg.StateDir, cfg.Timeout = filepath.Join(e.base, "state3"), 2*time.Second
	s, err := contract.NewServer(cfg, "t", mcptest.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if err := fsops.Register(s, fsops.Options{}); err != nil {
		t.Fatal(err)
	}
	r := mcptest.Connect(t, s).Call("filesystem_apply_changes", changes(ch("op", "write", "path", filepath.Join(e.root, "n.txt"), "content", "x")))
	if !r.Success || e.get("n.txt") != "x" {
		t.Fatalf("want a write: %+v", r.Errors)
	}
}

func TestWriteIsRefusedWhenTheRootFolderWasMovedAndReplaced(t *testing.T) {
	e := newEnv(t, withConfig(quick))
	moved := e.root + "-moved"
	if err := os.Rename(e.root, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(e.root, 0o755); err != nil {
		t.Fatal(err)
	}
	r, _ := e.apply(changes(ch("op", "write", "path", "f.txt", "content", "agent\n")))
	_, inMoved := os.Stat(filepath.Join(moved, "f.txt"))
	if r.Success || !r.HasError(contract.InvalidState) || inMoved == nil || e.exists("f.txt") {
		t.Fatalf("want INVALID_STATE and no write: %+v", r.Errors)
	}
	if !strings.Contains(r.Errors[0].Message, "restart") {
		t.Fatalf("the message must say to restart the server: %s", r.Errors[0].Message)
	}
}
