//go:build windows

package gitops

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

// lockOpenFlags: Windows has no O_NOFOLLOW; the state directory is under the person's profile.
const lockOpenFlags = os.O_CREATE | os.O_RDWR

func isLinkLoop(error) bool { return false }

// tryLockFile reports held false, and no error, when another handle holds the lock.
func tryLockFile(f *os.File) (held bool, err error) {
	err = windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, new(windows.Overlapped))
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, windows.ERROR_LOCK_VIOLATION):
		return false, nil
	}
	return false, err
}

func unlockFile(f *os.File) {
	_ = windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, new(windows.Overlapped))
}

// checkLockDir checks nothing on Windows, where the default state directory is under the
// person's own profile.
func checkLockDir(string) error { return nil }

// gitAlive is false on Windows: a git that a dead server left running is not waited for. This
// code was compiled for Windows, never run there.
func gitAlive(int) bool { return false }
