package fsops

import (
	"context"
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
