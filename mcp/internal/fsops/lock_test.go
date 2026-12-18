package fsops_test

import (
	"context"
	"testing"
	"time"

	"github.com/is-equal/nudge/mcp/internal/contract"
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
