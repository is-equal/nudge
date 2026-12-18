//go:build unix

package fsops_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/is-equal/nudge/mcp/internal/contract"
	"github.com/is-equal/nudge/mcp/internal/fsops"
)

func TestLockOfAFolderSwappedForAFifoDoesNotBlockPastTheContext(t *testing.T) {
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	p := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(p, 0o644); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		if rel, err := fsops.LockExclusive(ctx, func() []string { return []string{p} }); err == nil {
			rel()
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		if f, err := os.OpenFile(p, os.O_WRONLY, 0); err == nil {
			f.Close()
		}
		t.Fatal("the lock blocked in open(2) on a FIFO past its context")
	}
}

// lowerFileLimit makes a test hit the limit of open files, and gives the limit back.
func lowerFileLimit(t *testing.T, n uint64) {
	t.Helper()
	var old syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &old); err != nil {
		t.Skip("no rlimit")
	}
	if err := syscall.Setrlimit(syscall.RLIMIT_NOFILE, &syscall.Rlimit{Cur: n, Max: old.Max}); err != nil {
		t.Skip("cannot lower the limit")
	}
	t.Cleanup(func() { _ = syscall.Setrlimit(syscall.RLIMIT_NOFILE, &old) })
}

func TestBatchInManyDeepDistinctFoldersLocksADeepestCommonAncestorInsteadOfRunningOutOfFds(t *testing.T) {
	e := newEnv(t)
	var cs []map[string]any
	for i := 0; i < 60; i++ {
		rel := filepath.Join(fmt.Sprintf("c%d", i), strings.Repeat("d/", 14))
		if err := os.MkdirAll(filepath.Join(e.root, rel), 0o755); err != nil {
			t.Fatal(err)
		}
		cs = append(cs, ch("op", "write", "path", filepath.ToSlash(filepath.Join(rel, "f.txt")), "content", "x\n"))
	}
	lowerFileLimit(t, 400)
	if r, _ := e.apply(changes(cs...)); !r.Success {
		t.Fatalf("a valid batch must work: %s %+v", r.Summary, r.Errors)
	}
}

func TestRunningOutOfFileDescriptorsGivesLimitExceededAndNotInternalError(t *testing.T) {
	e := newEnv(t, withOptions(fsops.Options{MaxBatch: 400}))
	var cs []map[string]any
	for i := 0; i < 300; i++ {
		if err := os.Mkdir(filepath.Join(e.root, fmt.Sprintf("f%d", i)), 0o755); err != nil {
			t.Fatal(err)
		}
		cs = append(cs, ch("op", "write", "path", fmt.Sprintf("f%d/x.txt", i), "content", "x\n"))
	}
	lowerFileLimit(t, 120)
	r, _ := e.apply(changes(cs...))
	if r.Success || !r.HasError(contract.LimitExceeded) || r.HasError(contract.InternalError) {
		t.Fatalf("want LIMIT_EXCEEDED: %+v", r.Errors)
	}
}
