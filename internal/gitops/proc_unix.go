//go:build unix

package gitops

import (
	"os/exec"
	"syscall"
	"time"
)

// killGrace is how long git has to clean up after SIGTERM before the whole group is killed, and
// groupWait is the longest a call waits for the group to be gone.
const (
	killGrace = 2 * time.Second
	groupWait = 5 * time.Second
)

// A new session gives git its own process group to kill as a whole, and no controlling
// terminal, so an ssh or gpg prompt fails at once instead of waiting for a tty that nobody reads.
// SIGTERM comes first: git removes its lock files on SIGTERM, but not on SIGKILL.
func configureProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
}

// reapGroup runs after a cancelled command. It waits until no process of git's group is left,
// sends SIGKILL to the group after killGrace, and gives up after groupWait. A hook that ignores
// SIGTERM would otherwise run on after the call returned and write to the repository.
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
