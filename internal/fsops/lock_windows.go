//go:build windows

package fsops

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// tryLock reports held false, and no error, when another process holds the lock.
func tryLock(f *os.File) (held bool, err error) {
	err = windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, new(windows.Overlapped))
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, windows.ERROR_LOCK_VIOLATION):
		return false, nil
	}
	return false, err
}

func unlock(f *os.File) {
	_ = windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, new(windows.Overlapped))
}

// dirID is the identity of a folder on Windows: the volume serial number and the 128-bit file ID,
// which ReFS needs and NTFS fills too. It follows the folder when it is renamed.
type dirID struct{ a, b, c uint64 }

// dirHandle is a folder opened for locking. Windows cannot lock a directory handle, so the lock
// is on a file under %LOCALAPPDATA%\nudge\locks named by the identity of the folder, which is the
// same for every tool, whatever its TMP, a mapped drive, a UNC path or a rename of the folder.
// This code was written from the documentation and compiled, never run on Windows.
type dirHandle struct {
	file *os.File
	id   dirID
}

type fileIDInfo struct {
	VolumeSerialNumber uint64
	FileID             [16]byte
}

func openFolder(r lockReq) (*os.File, error) {
	if r.root != nil {
		return r.root.Open(r.rel)
	}
	return os.Open(r.path)
}

// identityOf reads the identity of an open folder.
func identityOf(f *os.File) (dirID, error) {
	handle := windows.Handle(f.Fd())
	var basic windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &basic); err != nil {
		return dirID{}, err
	}
	if basic.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 {
		return dirID{}, syscall.ENOTDIR
	}
	var info fileIDInfo
	if err := windows.GetFileInformationByHandleEx(handle, windows.FileIdInfo, (*byte)(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		return dirID{}, err
	}
	return dirID{info.VolumeSerialNumber, binary.LittleEndian.Uint64(info.FileID[:8]), binary.LittleEndian.Uint64(info.FileID[8:])}, nil
}

// statDir tells the identity of the requested folder; it opens it only for the call.
func statDir(r lockReq) (dirID, error) {
	f, err := openFolder(r)
	if err != nil {
		return dirID{}, err
	}
	defer f.Close()
	return identityOf(f)
}

func lockFilesDir() string {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, "nudge", "locks")
}

func openDir(r lockReq) (*dirHandle, error) {
	f, err := openFolder(r)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	id, err := identityOf(f)
	if err != nil {
		return nil, err
	}
	dir := lockFilesDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	name := fmt.Sprintf("%016x-%016x-%016x.lock", id.a, id.b, id.c)
	lock, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	_ = os.Chtimes(lock.Name(), now, now)
	return &dirHandle{file: lock, id: id}, nil
}

// sweepLockFiles removes the lock files that nobody used for a day and nobody holds, so they do
// not pile up. It runs at server start.
func sweepLockFiles() {
	dir := lockFilesDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || time.Since(info.ModTime()) < 24*time.Hour {
			continue
		}
		path := filepath.Join(dir, e.Name())
		f, err := os.OpenFile(path, os.O_RDWR, 0)
		if err != nil {
			continue
		}
		free, _ := tryLock(f)
		if free {
			unlock(f)
		}
		_ = f.Close()
		if free {
			_ = os.Remove(path)
		}
	}
}

// tryLock takes a shared or an exclusive lock without waiting.
func (h *dirHandle) tryLock(exclusive bool) (held bool, err error) {
	flags := uint32(windows.LOCKFILE_FAIL_IMMEDIATELY)
	if exclusive {
		flags |= windows.LOCKFILE_EXCLUSIVE_LOCK
	}
	err = windows.LockFileEx(windows.Handle(h.file.Fd()), flags, 0, 1, 0, new(windows.Overlapped))
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, windows.ERROR_LOCK_VIOLATION):
		return false, nil
	}
	return false, err
}

func (h *dirHandle) release() {
	_ = windows.UnlockFileEx(windows.Handle(h.file.Fd()), 0, 1, 0, new(windows.Overlapped))
	_ = h.file.Close()
}
func (h *dirHandle) close() { _ = h.file.Close() }
