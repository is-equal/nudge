//go:build unix

package fsops

import (
	"os/exec"
	"syscall"
	"time"
)

// killGrace is how long git has to stop after SIGTERM before its group is killed, and groupWait is
// the longest a call waits for the group to be gone. They mirror internal/gitops.
const (
	killGrace = 2 * time.Second
	groupWait = 5 * time.Second
)

// A new session gives git its own process group to kill as a whole, and no controlling terminal.
func configureProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
}

// reapGroup waits until no process of git's group is left, sends SIGKILL after killGrace and gives
// up after groupWait, so nothing that git started runs on after the call returned.
func reapGroup(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	pgid := cmd.Process.Pid
	start := time.Now()
	killed := false
	for time.Since(start) < groupWait {
		if err := syscall.Kill(-pgid, 0); err == syscall.ESRCH {
			return
		}
		if !killed && time.Since(start) >= killGrace {
			killed = true
			_ = syscall.Kill(-pgid, syscall.SIGKILL)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
