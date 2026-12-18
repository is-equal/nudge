//go:build unix

package gitops

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
)

// lockOpenFlags never follow a symbolic link in place of a lock file.
const lockOpenFlags = os.O_CREATE | os.O_RDWR | syscall.O_NOFOLLOW

func isLinkLoop(err error) bool { return errors.Is(err, syscall.ELOOP) }

// tryLockFile reports held false, and no error, when another open file holds the lock. flock
// locks belong to the open file, so two calls of one process exclude each other too.
func tryLockFile(f *os.File) (held bool, err error) {
	err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, unix.EWOULDBLOCK):
		return false, nil
	}
	return false, err
}

func unlockFile(f *os.File) { _ = unix.Flock(int(f.Fd()), unix.LOCK_UN) }

// checkLockDir refuses a lock folder that is a symbolic link, that another user owns or that
// others can enter (it must have mode 0700), and a folder above it that another user could
// replace: one of this user's that others can write to, or one of another user's, up to the
// first folder that root owns, which must be closed to others or sticky, as /tmp is.
func checkLockDir(dir string) error {
	st, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if sys, ok := st.Sys().(*syscall.Stat_t); !st.IsDir() || !ok || int(sys.Uid) != os.Getuid() || st.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%s must be a directory of this user with mode 0700", dir)
	}
	for d := filepath.Dir(dir); ; d = filepath.Dir(d) {
		st, err := os.Stat(d)
		if err != nil {
			return err
		}
		sys, ok := st.Sys().(*syscall.Stat_t)
		othersWrite := st.Mode().Perm()&0o002 != 0 && st.Mode()&os.ModeSticky == 0
		switch {
		case !ok:
			return fmt.Errorf("cannot read the owner of %s", d)
		case int(sys.Uid) == os.Getuid() && !othersWrite:
		case sys.Uid == 0 && !othersWrite:
			return nil
		default:
			return fmt.Errorf("%s, above the lock folder, can be changed by another user", d)
		}
		if filepath.Dir(d) == d {
			return nil
		}
	}
}

// gitAlive tells that the git command with this pid still runs. git runs in its own session, so
// it leads a process group with its pid; a pid that the OS gave to another process since is not
// such a leader, unless by a rare chance.
func gitAlive(pid int) bool {
	if err := unix.Kill(pid, 0); err != nil && !errors.Is(err, unix.EPERM) {
		return false
	}
	pgid, err := unix.Getpgid(pid)
	return err == nil && pgid == pid
}
