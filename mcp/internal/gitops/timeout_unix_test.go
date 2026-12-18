//go:build unix

package gitops_test

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/is-equal/nudge/mcp/internal/contract"
	"github.com/is-equal/nudge/mcp/internal/gitops"
	"github.com/is-equal/nudge/mcp/internal/mcptest"
)

func TestAHangingHookTimesOutAndItsProcessIsKilled(t *testing.T) {
	t.Parallel()
	dir := stagedRepo(t)
	pidFile := filepath.Join(t.TempDir(), "pid")
	write(t, dir, ".git/hooks/pre-commit", "#!/bin/sh\nsleep 60 &\necho $! > "+pidFile+"\nwait\n")
	chmodExec(t, filepath.Join(dir, ".git/hooks/pre-commit"))
	cfg := mcptest.Config("git-mcp", dir)
	cfg.Timeout = 2 * time.Second
	c := connectWith(t, cfg, gitops.Options{WriteTimeout: 2 * time.Second})
	r := c.Call("git_create_commit", args{"message": "feat: slow"})
	wantCode(t, r, contract.OperationTimeout)
	// Wait for the hook's marker file instead of assuming how fast it started.
	var pid int
	for until := time.Now().Add(5 * time.Second); time.Now().Before(until) && pid == 0; time.Sleep(20 * time.Millisecond) {
		if data, err := os.ReadFile(pidFile); err == nil {
			pid, _ = strconv.Atoi(strings.TrimSpace(string(data)))
		}
	}
	if pid == 0 {
		t.Fatal("the hook never started")
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if syscall.Kill(pid, 0) != nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	syscall.Kill(pid, syscall.SIGKILL)
	t.Fatal("the hook process survived the timeout")
}
