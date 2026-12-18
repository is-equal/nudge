package gitops

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/is-equal/nudge/mcp/internal/contract"
)

// lockEnv is set in the environment of every git command that runs under the repository lock, so
// a hook that starts a git-mcp write on the same repository fails at once instead of waiting for
// the lock that its own commit holds.
const lockEnv = "NUDGE_GIT_MCP_LOCK"

// repoLock is the repository lock that a write call holds. The lock file also records the process
// id of the git command that runs under it, see track.
type repoLock struct {
	file *os.File
	key  string
	mu   sync.Mutex
}

// track records pid as the git command that runs under the lock, or clears the record with 0. If
// the server dies, the OS frees the lock, but git and its hooks run on; the next holder reads the
// record and waits until that git has exited, see waitOrphan.
func (l *repoLock) track(pid int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	_ = l.file.Truncate(0)
	if pid != 0 {
		_, _ = l.file.WriteAt([]byte(strconv.Itoa(pid)+"\n"), 0)
	}
}

// lockRepo serializes the write tools of every git-mcp process that shares the state directory,
// per repository. git takes its own locks per file (index.lock, a ref's lock), which leaves races
// between two git commands: git commit --only reads the index before it locks it, every commit
// writes the shared .git/COMMIT_EDITMSG, and auto maintenance repacks while the next command
// writes. With this lock, one git-mcp write tool runs its whole sequence of git commands at a time.
//
// The key is the common git directory of the top-most superproject inside the roots, so a linked
// worktree shares the lock of its main work tree, and a submodule the lock of its superproject,
// whose commands may write into it with submodule.recurse. Two files lie in the state directory:
// the lock itself and a turnstile. A call takes the turnstile, then the lock, then releases the
// turnstile, so a waiting call holds the turnstile and the holder's next call queues behind it: no
// process can starve another by taking the lock again at once. A call holds at most the turnstile
// while it waits, and only one lock, so there is no lock order to get wrong. The OS frees both
// when the process dies.
//
// The wait takes at most half of the time the call has left, so the work keeps the other half.
// When the wait runs out, the call answers a retryable CONCURRENT_MODIFICATION and has run nothing.
func (s *service) lockRepo(ctx context.Context, r *repo) (func(), *contract.Error) {
	key := s.lockKey(ctx, r)
	if os.Getenv(lockEnv) == key {
		return nil, contract.Errorf(contract.InvalidState, "this call comes from inside a hook or a command of a git-mcp write on the same repository, which holds the repository lock until the hook ends; a hook cannot write to the repository through git-mcp")
	}
	dir, err := s.lockDir()
	if err != nil {
		return nil, contract.Errorf(contract.PermissionDenied, "git-mcp keeps its repository locks in the state directory, which is not usable, so it does no writes: %s. Read-only tools still work. Fix the directory or pass another --state-dir", redact(err.Error()))
	}
	base := filepath.Join(dir, key)
	wait := ctx
	if deadline, ok := ctx.Deadline(); ok {
		var cancel context.CancelFunc
		wait, cancel = context.WithTimeout(ctx, time.Until(deadline)/2)
		defer cancel()
	}
	var held *repoLock
	unturn, err := lockFile(wait, base+".turnstile")
	if err == nil {
		var file *os.File
		file, err = lockFileHandle(wait, base+".lock")
		unturn()
		if err == nil {
			held = &repoLock{file: file, key: key}
			err = waitOrphan(wait, file)
		}
	}
	if err != nil {
		if held != nil {
			unlockFile(held.file)
			_ = held.file.Close()
		}
		switch {
		case ctx.Err() != nil:
			return nil, contract.Errorf(contract.OperationCancelled, "the call was cancelled while it waited for another git-mcp call on this repository; nothing was changed")
		case errors.Is(err, context.DeadlineExceeded):
			return nil, contract.Errorf(contract.ConcurrentModification, "another git-mcp call, or the git it started, is still writing to this repository, and this call waited half of its time limit; nothing was changed; wait a moment and retry")
		}
		return nil, contract.Errorf(contract.PermissionDenied, "could not take the repository lock in the state directory: %s", redact(err.Error()))
	}
	r.lock = held
	r.env = append(r.env, lockEnv+"="+key)
	return func() {
		held.track(0)
		unlockFile(held.file)
		_ = held.file.Close()
	}, nil
}

// waitOrphan waits until the git command that the lock file records has exited. A record is left
// only by a holder that died while its git ran.
func waitOrphan(ctx context.Context, file *os.File) error {
	buf := make([]byte, 32)
	n, _ := file.ReadAt(buf, 0)
	pid, err := strconv.Atoi(strings.TrimSpace(string(buf[:n])))
	if err != nil || pid <= 0 {
		return nil
	}
	for wait := time.Millisecond; gitAlive(pid); wait = min(wait*2, 50*time.Millisecond) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
	_ = file.Truncate(0)
	return nil
}

// lockKey names the lock of a repository: a hash of the real common git directory of its top-most
// superproject that lies inside the roots. The walk runs git with core.fsmonitor=false, as
// discovery does, and stops at a superproject outside the roots.
func (s *service) lockKey(ctx context.Context, r *repo) string {
	common, top := r.common, r.top
	for range 16 {
		out, err := s.try(ctx, top, spec{args: []string{"rev-parse", "--show-superproject-working-tree"}, readOnly: true, config: [][2]string{{"core.fsmonitor", "false"}}})
		super := strings.TrimSpace(out.stdout)
		if err != nil || out.failed() || super == "" {
			break
		}
		if _, _, e := s.srv.Roots.Resolve(super); e != nil {
			break
		}
		out, err = s.try(ctx, super, spec{args: []string{"rev-parse", "--path-format=absolute", "--git-common-dir"}, readOnly: true, config: [][2]string{{"core.fsmonitor", "false"}}})
		if err != nil || out.failed() || strings.TrimSpace(out.stdout) == "" {
			break
		}
		common, top = realOrClean(strings.TrimSpace(out.stdout)), super
	}
	sum := sha256.Sum256([]byte(common))
	return hex.EncodeToString(sum[:])[:16]
}

// lockDir returns the folder of the lock files, repo-locks in the state directory, and checks
// that no other user can change it, see checkLockDir. Without a state directory it uses one per
// user in the temporary folder, as the contract's default does.
func (s *service) lockDir() (string, error) {
	base := s.srv.Cfg.StateDir
	if base == "" {
		base = filepath.Join(os.TempDir(), fmt.Sprintf("nudge-%d", os.Getuid()), "git-mcp")
	}
	dir := filepath.Join(base, "repo-locks")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return dir, checkLockDir(dir)
}

// lockFile takes an exclusive lock on a file that it creates, with its folder, and returns its
// release.
func lockFile(ctx context.Context, path string) (func(), error) {
	file, err := lockFileHandle(ctx, path)
	if err != nil {
		return nil, err
	}
	return func() { unlockFile(file); _ = file.Close() }, nil
}

// lockFileHandle takes an exclusive lock on a file and returns it open. It polls, so the wait
// follows ctx. It never follows a symbolic link where the OS can refuse one.
func lockFileHandle(ctx context.Context, path string) (*os.File, error) {
	file, err := os.OpenFile(path, lockOpenFlags, 0o600)
	if err != nil {
		if isLinkLoop(err) {
			return nil, fmt.Errorf("%s is a symbolic link; refused", path)
		}
		return nil, err
	}
	for wait := time.Millisecond; ; wait = min(wait*2, 20*time.Millisecond) {
		held, err := tryLockFile(file)
		if err != nil {
			_ = file.Close()
			return nil, err
		}
		if held {
			return file, nil
		}
		select {
		case <-ctx.Done():
			_ = file.Close()
			return nil, ctx.Err()
		case <-time.After(wait):
		}
	}
}
