package fsops_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/is-equal/nudge/mcp/internal/contract"
	"github.com/is-equal/nudge/mcp/internal/fsops"
)

func quick(c *contract.Config) { c.Timeout = 500 * time.Millisecond }

func TestMoveOfAFolderWaitsForAWriterInsideIt(t *testing.T) {
	e := newEnv(t, withConfig(quick))
	e.put("D/sub/f.txt", "one\n")
	release, err := fsops.HoldWriter(e.root, filepath.Join(e.root, "D", "sub", "f.txt"), false, "")
	if err != nil {
		t.Fatal(err)
	}
	r, _ := e.apply(changes(ch("op", "move", "path", "D", "to", "E")))
	if r.Success || !r.HasError(contract.OperationTimeout) || !e.exists("D/sub/f.txt") || e.exists("E") {
		t.Fatalf("want OPERATION_TIMEOUT and no move: %+v", r.Errors)
	}
	release()
	if r, _ := e.apply(changes(ch("op", "move", "path", "D", "to", "E"))); !r.Success || !e.exists("E/sub/f.txt") {
		t.Fatalf("after the writer is done the move must work: %+v", r.Errors)
	}
}

func TestRecursiveDeleteOfAFolderWaitsForAWriterInsideIt(t *testing.T) {
	e := newEnv(t, withConfig(func(c *contract.Config) { quick(c); allowDestructive(c) }))
	e.put("D/sub/f.txt", "one\n")
	release, err := fsops.HoldWriter(e.root, filepath.Join(e.root, "D", "sub", "f.txt"), false, "")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	r, _ := e.apply(changes(ch("op", "delete", "path", "D", "recursive", true)))
	if r.Success || !r.HasError(contract.OperationTimeout) || !e.exists("D/sub/f.txt") {
		t.Fatalf("want OPERATION_TIMEOUT and nothing deleted: %+v", r.Errors)
	}
}

func TestWritersInTheSameFolderAndInDifferentFoldersBehaveAsExpected(t *testing.T) {
	e := newEnv(t, withConfig(quick))
	e.put("a/x.txt", "x\n")
	e.put("b/y.txt", "y\n")
	release, err := fsops.HoldWriter(e.root, filepath.Join(e.root, "a", "x.txt"), false, "")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if r, _ := e.apply(changes(ch("op", "write", "path", "b/new.txt", "content", "n\n"))); !r.Success {
		t.Fatalf("a writer in another folder must not wait: %+v", r.Errors)
	}
	if r, _ := e.apply(changes(ch("op", "write", "path", "a/new.txt", "content", "n\n"))); r.Success || !r.HasError(contract.OperationTimeout) {
		t.Fatalf("a writer in the same folder must wait: %+v", r.Errors)
	}
}

func TestCallsNamingTheSameFoldersWithAnotherCaseDoNotDeadlock(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	for _, d := range []string{"a", "b"} {
		if err := os.Mkdir(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "A")); err != nil {
		t.Skip("case-sensitive disk")
	}
	j := func(n string) string { return filepath.Join(root, n) }
	lock := func(names ...string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 700*time.Millisecond)
		defer cancel()
		rel, err := fsops.LockExclusive(ctx, func() []string { return []string{j(names[0]), j(names[1])} })
		if err == nil {
			time.Sleep(10 * time.Millisecond)
			rel()
		}
		return err
	}
	for trial := 0; trial < 10; trial++ {
		res := make(chan error, 2)
		go func() { res <- lock("a", "B") }()
		go func() { res <- lock("A", "b") }()
		if e1, e2 := <-res, <-res; errors.Is(e1, context.DeadlineExceeded) || errors.Is(e2, context.DeadlineExceeded) {
			t.Fatalf("trial %d deadlocked: %v / %v", trial, e1, e2)
		}
	}
}

func TestLockOfAFolderThatWasReplacedWhileTheCallWaitedIsNotKept(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	ab := filepath.Join(root, "a", "b")
	if err := os.MkdirAll(ab, 0o755); err != nil {
		t.Fatal(err)
	}
	calls := 0
	rel, err := fsops.LockExclusive(context.Background(), func() []string {
		if calls++; calls == 2 {
			_ = os.Rename(ab, ab+".old")
			_ = os.Mkdir(ab, 0o755)
		}
		return []string{ab}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer rel()
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if rel2, err := fsops.LockExclusive(ctx, func() []string { return []string{ab} }); err == nil {
		rel2()
		t.Fatal("two callers hold the lock of the folder at the same path")
	}
}

func TestFolderThatVanishesBeforeItsLockIsOpenedMakesTheCallWorkOutTheSetAgain(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	ab := filepath.Join(root, "a", "b")
	if err := os.MkdirAll(ab, 0o755); err != nil {
		t.Fatal(err)
	}
	calls := 0
	rel, err := fsops.LockExclusive(context.Background(), func() []string {
		if calls++; calls == 1 {
			_ = os.Remove(ab)
			return []string{ab}
		}
		return []string{filepath.Join(root, "a")}
	})
	if err != nil {
		t.Fatalf("want a lock on the nearest folder that exists: %v", err)
	}
	rel()
}

// os.Root opens each folder of a path for reading, so a write into a folder that has no read bit
// fails with PERMISSION_DENIED whatever the lock does. The lock must not be the reason: it takes
// the nearest readable folder instead, and the error is the operating system's, not INTERNAL_ERROR.
func TestFolderWithoutReadPermissionDoesNotMakeTheLockFail(t *testing.T) {
	e := newEnv(t)
	drop := filepath.Join(e.root, "drop")
	if err := os.Mkdir(drop, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(drop, 0o333); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(drop, 0o755)
	r, _ := e.apply(changes(ch("op", "write", "path", "drop/f.txt", "content", "x\n")))
	if r.HasError(contract.InternalError) || (!r.Success && !r.HasError(contract.PermissionDenied)) {
		t.Fatalf("want success or the permission error of the file system, not a lock failure: %+v", r.Errors)
	}
}

func TestBatchOfMovesAcrossManyFoldersTakesItsLocks(t *testing.T) {
	e := newEnv(t)
	var cs []map[string]any
	for i := 0; i < 100; i++ {
		s, d := "s"+string(rune('a'+i%26))+string(rune('a'+i/26)), "d"+string(rune('a'+i%26))+string(rune('a'+i/26))
		e.put(s+"/f.txt", "x\n")
		_ = os.Mkdir(filepath.Join(e.root, d), 0o755)
		cs = append(cs, ch("op", "move", "path", s+"/f.txt", "to", d+"/f.txt"))
	}
	if r, _ := e.apply(changes(cs...)); !r.Success {
		t.Fatalf("batch failed: %+v", r.Errors)
	}
}

func TestMoveOfAParentIsNotStarvedByWritersThatTakeTurns(t *testing.T) {
	e := newEnv(t, withConfig(func(c *contract.Config) { c.Timeout = 2 * time.Second }))
	e.put("D/a/f.txt", "a\n")
	e.put("D/b/f.txt", "b\n")
	var stop atomic.Bool
	var wg sync.WaitGroup
	writer := func(sub string, delay time.Duration) {
		defer wg.Done()
		time.Sleep(delay)
		for !stop.Load() {
			rel, err := fsops.HoldWriter(e.root, filepath.Join(e.root, "D", sub, "f.txt"), false, e.projectStateDir())
			if err != nil {
				t.Error(err)
				return
			}
			time.Sleep(30 * time.Millisecond)
			rel()
		}
	}
	wg.Add(2)
	go writer("a", 0)
	go writer("b", 15*time.Millisecond)
	time.Sleep(50 * time.Millisecond)
	r, _ := e.apply(changes(ch("op", "move", "path", "D", "to", "E")))
	stop.Store(true)
	wg.Wait()
	if !r.Success || !e.exists("E/a/f.txt") {
		t.Fatalf("the move must get its turn: %+v", r.Errors)
	}
}
