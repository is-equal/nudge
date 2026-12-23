package fsops

import (
	"context"
	"github.com/is-equal/nudge/internal/contract"
	"os"
	"path/filepath"
)

// HoldWriter takes the locks that a server rooted at root takes to change abs, as another server
// process would, and returns the function that frees them. With turnstileDir it also queues on the
// turnstile of that state directory, as a server does.
func HoldWriter(root, abs string, isDir bool, turnstileDir string) (func(), error) {
	handle, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	turnstile := ""
	if turnstileDir != "" {
		turnstile = filepath.Join(turnstileDir, "turnstile")
	}
	release, err := lockDirs(context.Background(), func() []lockReq { return writerLocks(root, handle, abs, isDir) }, turnstile)
	if err != nil {
		handle.Close()
		return nil, err
	}
	return func() { release(); handle.Close() }, nil
}

// ProjectKey is the name of the state directory of the project with these roots.
func ProjectKey(roots []string) string { return projectKey(roots) }

// LockExclusive takes an exclusive lock on each folder that dirs lists, with the context of a call.
func LockExclusive(ctx context.Context, dirs func() []string) (func(), error) {
	return lockDirs(ctx, func() []lockReq {
		var reqs []lockReq
		for _, d := range dirs() {
			reqs = append(reqs, lockReq{path: d, exclusive: true})
		}
		return reqs
	}, "")
}

// RegisterForTest is Register that also returns a function which saves a backup of paths, as an
// apply does before its changes, so a test can make a backup of a known state without a change.
func RegisterForTest(s *contract.Server, opts Options) (func(label string, paths ...string) (string, error), error) {
	f, err := register(s, opts)
	if err != nil {
		return nil, err
	}
	return func(label string, paths ...string) (string, error) {
		var targets []loc
		for _, p := range paths {
			l, e := f.locate(nil, p)
			if e != nil {
				return "", e
			}
			targets = append(targets, l)
		}
		m, e := f.snapshot(targets, label, "")
		if e != nil {
			return "", e
		}
		return m.ID, nil
	}, nil
}

// SensitiveIn reports whether p, below the home folder home, is a path the person allows by name.
var SensitiveIn = sensitiveIn

// RollbackForTest saves a backup of path, runs between, and then rolls the call back as an apply
// does after a failed change. No tool call can make a folder lose its write permission half way.
func RollbackForTest(s *contract.Server, path string, between func()) (res contract.Result, rolledBack bool, backupID string, err error) {
	f, err := register(s, Options{})
	if err != nil {
		return res, false, "", err
	}
	l, e := f.locate(nil, path)
	if e != nil {
		return res, false, "", e
	}
	m, e := f.snapshot([]loc{l}, "", "")
	if e != nil {
		return res, false, "", e
	}
	a := &application{f: f, ac: writing(nil), mode: contract.AllOrNothing, data: applyData{BackupID: m.ID, Results: make([]applyResult, 1)}}
	a.record(0, contract.Errorf(contract.PermissionDenied, "the change failed"))
	between()
	res = a.rollback(m, 0)
	return res, a.data.RolledBack, a.data.BackupID, nil
}
