//go:build !windows

package fsops

import (
	"errors"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// tryLock reports held false, and no error, when another process holds the lock.
func tryLock(f *os.File) (held bool, err error) {
	err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, unix.EWOULDBLOCK):
		return false, nil
	}
	return false, err
}

func unlock(f *os.File) { _ = unix.Flock(int(f.Fd()), unix.LOCK_UN) }

// dirID is the identity of a folder: the device and the inode on Unix.
type dirID struct{ a, b, c uint64 }

// dirHandle is a folder opened for locking. flock locks belong to the open file, so a process
// must hold one handle per folder; lockDirs merges by dirID for that.
type dirHandle struct {
	file *os.File
	id   dirID
}

// dirFlags open a folder without ever blocking: a FIFO that replaced the folder fails with ENOTDIR.
const dirFlags = os.O_RDONLY | unix.O_DIRECTORY | unix.O_NONBLOCK | unix.O_CLOEXEC

func idOf(st os.FileInfo) (dirID, bool) {
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok || !st.IsDir() {
		return dirID{}, false
	}
	return dirID{a: uint64(sys.Dev), b: uint64(sys.Ino)}, true //nolint:unconvert
}

// statDir tells the identity of the requested folder without opening it.
func statDir(r lockReq) (dirID, error) {
	var st os.FileInfo
	var err error
	if r.root != nil {
		st, err = r.root.Stat(r.rel)
	} else {
		st, err = os.Stat(r.path)
	}
	if err != nil {
		return dirID{}, err
	}
	id, ok := idOf(st)
	if !ok {
		return dirID{}, syscall.ENOTDIR
	}
	return id, nil
}

func openDir(r lockReq) (*dirHandle, error) {
	var f *os.File
	var err error
	if r.root != nil {
		f, err = r.root.OpenFile(r.rel, dirFlags, 0)
	} else {
		f, err = os.OpenFile(r.path, dirFlags, 0)
	}
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	id, ok := idOf(st)
	if !ok {
		_ = f.Close()
		return nil, syscall.ENOTDIR
	}
	return &dirHandle{file: f, id: id}, nil
}

// tryLock takes a shared or an exclusive lock without waiting; held is false when another holder
// stops it.
func (h *dirHandle) tryLock(exclusive bool) (held bool, err error) {
	mode := unix.LOCK_SH
	if exclusive {
		mode = unix.LOCK_EX
	}
	err = unix.Flock(int(h.file.Fd()), mode|unix.LOCK_NB)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, unix.EWOULDBLOCK):
		return false, nil
	}
	return false, err
}

func (h *dirHandle) release() { _ = unix.Flock(int(h.file.Fd()), unix.LOCK_UN); _ = h.file.Close() }
func (h *dirHandle) close()   { _ = h.file.Close() }

// sweepLockFiles has nothing to remove on Unix: the locks are on the folders themselves.
func sweepLockFiles() {}
