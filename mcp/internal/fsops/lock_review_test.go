package fsops_test

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/is-equal/nudge/mcp/internal/contract"
	"github.com/is-equal/nudge/mcp/internal/fsops"
)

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
