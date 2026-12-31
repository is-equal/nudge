// Package fsops implements the tools of filesystem-mcp: reading, listing, searching, changing and
// backing up files inside the configured roots. Every access goes through an os.Root, which
// refuses ".." and symlinks that leave the root.
package fsops

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/is-equal/nudge/internal/contract"
)

// Options are the limits of the file tools. A zero value takes the default.
type Options struct {
	MaxFileBytes int64
	MaxBatch     int
	MaxResults   int
	// BackupKeep is the number of newest backups of a project that stay.
	BackupKeep int
	// BackupMaxAge removes a backup older than this, and an applied record too.
	BackupMaxAge time.Duration
	// BackupMaxBytes removes the oldest backups while a project's backups total more than this.
	BackupMaxBytes int64
	// GitTimeout bounds each git command that a search or a listing runs; default 5 seconds.
	GitTimeout time.Duration
}

func (o Options) withDefaults() Options {
	if o.MaxFileBytes <= 0 {
		o.MaxFileBytes = 2 << 20
	}
	if o.MaxBatch <= 0 {
		o.MaxBatch = 100
	}
	if o.MaxResults <= 0 {
		o.MaxResults = 1000
	}
	if o.BackupKeep <= 0 {
		o.BackupKeep = 20
	}
	if o.BackupMaxBytes <= 0 {
		o.BackupMaxBytes = 100 << 20
	}
	if o.GitTimeout <= 0 {
		o.GitTimeout = 5 * time.Second
	}
	if o.BackupMaxAge <= 0 {
		o.BackupMaxAge = 24 * time.Hour
	}
	return o
}

type server struct {
	s     *contract.Server
	opts  Options
	roots map[string]*os.Root
	// writing lets one call of this process at a time wait for the lock of the project, so the
	// wait can end with the call's context. The lock of the project covers the other processes.
	writing chan struct{}
	backups *backupStore
	// secrets are the secret-file rules of each root, from its nudge.yaml.
	secrets map[string]*secrets
	// out holds what the person allowed outside the project (outside.go).
	out outsideState
}

// Register opens each root and adds the file tools to s.
func Register(s *contract.Server, opts Options) error {
	_, err := register(s, opts)
	return err
}

func register(s *contract.Server, opts Options) (*server, error) {
	f := &server{s: s, opts: opts.withDefaults(), writing: make(chan struct{}, 1)}
	sweepLockFiles()
	if err := s.OnRoots(f.open); err != nil {
		return nil, err
	}
	f.addReadTools()
	f.addListTools()
	f.addSearchTool()
	f.addDiffTool()
	f.addChangeTools()
	f.addReplaceTool()
	f.addBackupTools()
	return f, nil
}

// open opens each root and the backup store of the project. It runs once, before the first tool.
func (f *server) open(roots *contract.Roots) error {
	opened := map[string]*os.Root{}
	for _, dir := range roots.All() {
		r, err := os.OpenRoot(dir)
		if err != nil {
			for _, o := range opened {
				o.Close()
			}
			return fmt.Errorf("open root %s: %w", dir, err)
		}
		opened[dir] = r
	}
	f.roots = opened
	f.secrets = map[string]*secrets{}
	for dir, r := range opened {
		// A temp folder has no nudge.yaml of the project; one planted there must not decide anything.
		if !roots.IsTemp(dir) {
			f.secrets[dir] = loadSecrets(r.FS(), dir, f.opts.GitTimeout)
		}
	}
	f.backups = newBackupStore(f.s.Cfg.StateDir, projectKey(roots.Dirs()))
	f.pruneAtStart()
	return nil
}

// pruneAtStart applies the retention rules to the backups of the project when the server starts,
// so a backup does not wait for the next one to be removed. It holds the lock of the state
// directory, as a save does, and gives up when another server has it. A project without
// backups, a read-only server and a server without a state directory do nothing, so a start
// never creates the state directory.
func (f *server) pruneAtStart() {
	if f.s.Cfg.StateDir == "" || f.s.Cfg.Profile == "read" {
		return
	}
	dir, err := f.backups.projectDir(false)
	if err != nil {
		return
	}
	if _, err := os.Stat(filepath.Join(dir, "backups")); err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	unlock, err := lockProject(ctx, dir)
	if err != nil {
		return
	}
	defer unlock()
	if root, err := f.backups.open(false); err == nil {
		f.prune(root, "")
	}
}

// limited builds a LIMIT_EXCEEDED error that names the limit with its value and the flag that
// sets it ("" for a fixed limit), and says how to split or narrow the call.
func limited(problem, limit, flag, advice string) *contract.Error {
	setBy := "fixed, no flag changes it"
	if flag != "" {
		setBy = "set with " + flag
	}
	return contract.Errorf(contract.LimitExceeded, "%s; the limit is %s (%s); %s", problem, limit, setBy, advice)
}

// batchLimit refuses a call with more items than --max-batch. The limit is a configured one, so
// the code is LIMIT_EXCEEDED and not a schema error.
func (f *server) batchLimit(n int, what string) *contract.Error {
	if n > f.opts.MaxBatch {
		return limited(fmt.Sprintf("%d %s in one call", n, what), fmt.Sprintf("%d %s per call", f.opts.MaxBatch, what), "--max-batch",
			fmt.Sprintf("split the call into several calls of at most %d %s", f.opts.MaxBatch, what))
	}
	return nil
}

func (f *server) fileLimit() string { return fmt.Sprintf("%d bytes per file", f.opts.MaxFileBytes) }

// responseBudget is the part of the response limit that content may use, which leaves room for
// the envelope and the other fields.
func (f *server) responseBudget() int {
	return f.s.MaxResponseBytes() * 8 / 10
}

// lockWrite makes the call the only one on the folders that it changes, in this process and in
// every other server process, until release. It is held for one call, never across calls. Pruning
// and every write run under it. The wait ends with the context of the call.
func (f *server) lockWrite(ctx context.Context, locs []loc) (release func(), e *contract.Error) {
	select {
	case f.writing <- struct{}{}:
	case <-ctx.Done():
		return nil, lockWaitError(ctx)
	}
	fail := func(err error) (func(), *contract.Error) {
		<-f.writing
		switch {
		case ctx.Err() != nil:
			return nil, lockWaitError(ctx)
		case errors.Is(err, syscall.EMFILE), errors.Is(err, syscall.ENFILE):
			return nil, limited("the call needs more folder locks than the process may hold open", "the open files of the process", "",
				"split the call into changes in fewer folders, or raise the limit of open files (ulimit -n) before you start the server")
		}
		return nil, contract.Errorf(contract.InternalError, "the project lock cannot be taken: %v", err)
	}
	if e := f.checkRoots(locs); e != nil {
		<-f.writing
		return nil, e
	}
	dir, err := f.backups.projectDir(true)
	if err != nil {
		return fail(err)
	}
	unlockDirs, err := lockDirs(ctx, func() []lockReq { return f.lockSet(locs) }, filepath.Join(dir, "turnstile"))
	if err != nil {
		return fail(err)
	}
	if e := f.checkRoots(locs); e != nil {
		unlockDirs()
		<-f.writing
		return nil, e
	}
	unlockState, err := lockProject(ctx, dir)
	if err != nil {
		unlockDirs()
		return fail(err)
	}
	return func() { unlockState(); unlockDirs(); <-f.writing }, nil
}

// checkRoots refuses a change when the folder at the path of a root is no longer the folder that
// the server opened at start, which happens when the root was moved and another one made in its
// place. The writes go through the opened folder, so they would land in the moved one.
func (f *server) checkRoots(locs []loc) *contract.Error {
	seen := map[string]bool{}
	for _, l := range locs {
		if seen[l.dir] {
			continue
		}
		seen[l.dir] = true
		opened, err1 := l.root.Stat(".")
		now, err2 := os.Stat(l.dir)
		if err1 != nil || err2 != nil || !os.SameFile(opened, now) {
			return contract.Errorf(contract.InvalidState, "the root folder %s was moved or replaced since the server started, so nothing was changed; restart the server", l.dir)
		}
	}
	return nil
}

func lockWaitError(ctx context.Context) *contract.Error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return contract.Errorf(contract.OperationTimeout, "another call is changing this project and did not finish in time; nothing was changed, so retry")
	}
	return contract.Errorf(contract.OperationCancelled, "the call was cancelled while it waited for another call on this project; nothing was changed")
}

// maxLockFolders bounds the folders that one call locks. Past it the call locks the deepest folder
// that holds all of them, exclusively, which is coarser and needs few descriptors.
const maxLockFolders = 512

// lockSet lists the folder locks for the paths of a call, see lockDirs: exclusive on the nearest
// existing folder above each path, where the path is created, changed or removed, and on the path
// itself when it is a folder, because a move, a copy over it, a delete or a restore changes its
// content; shared on every folder above, up to the filesystem root. The folders above this server's
// root are optional. With no path it locks the first root exclusively.
func (f *server) lockSet(locs []loc) []lockReq {
	var reqs []lockReq
	for _, l := range locs {
		isDir := false
		if st, err := l.root.Stat(l.rel); err == nil && st.IsDir() {
			isDir = true
		}
		reqs = append(reqs, writerLocks(l.dir, l.root, filepath.Join(l.dir, l.rel), isDir)...)
	}
	if len(reqs) == 0 {
		dir := f.s.Roots.Dirs()[0]
		return writerLocks(dir, f.rootOf(dir), dir, true)
	}
	if distinctFolders(reqs) > maxLockFolders {
		return f.commonAncestorLocks(locs)
	}
	return reqs
}

func distinctFolders(reqs []lockReq) int {
	seen := map[string]bool{}
	for _, r := range reqs {
		seen[r.path] = true
	}
	return len(seen)
}

// commonAncestorLocks locks, for each root, the deepest folder that holds every path of the call.
func (f *server) commonAncestorLocks(locs []loc) []lockReq {
	common := map[string]string{}
	for _, l := range locs {
		abs := filepath.Dir(filepath.Join(l.dir, l.rel))
		cur, ok := common[l.dir]
		if !ok {
			common[l.dir] = abs
			continue
		}
		for abs != cur && !strings.HasPrefix(abs, cur+string(filepath.Separator)) {
			cur = filepath.Dir(cur)
		}
		common[l.dir] = cur
	}
	for dir, at := range common {
		for at != dir {
			if st, err := os.Stat(at); err == nil && st.IsDir() {
				break
			}
			at = filepath.Dir(at)
		}
		common[dir] = at
	}
	var reqs []lockReq
	for dir, at := range common {
		reqs = append(reqs, writerLocks(dir, f.rootOf(dir), at, true)...)
	}
	return reqs
}

// writerLocks are the locks of a change to abs, for a server whose root is rootDir, opened as root.
func writerLocks(rootDir string, root *os.Root, abs string, isDir bool) []lockReq {
	inside := func(dir string) (string, bool) {
		rel, err := filepath.Rel(rootDir, dir)
		return rel, err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
	}
	req := func(dir string, exclusive bool) lockReq {
		if rel, ok := inside(dir); ok {
			return lockReq{root: root, rel: rel, path: dir, exclusive: exclusive}
		}
		return lockReq{path: dir, exclusive: exclusive, optional: true}
	}
	exists := func(dir string) bool {
		var st os.FileInfo
		var err error
		if rel, ok := inside(dir); ok {
			st, err = root.Stat(rel)
		} else {
			st, err = os.Stat(dir)
		}
		return err == nil && st.IsDir()
	}
	var reqs []lockReq
	if isDir {
		reqs = append(reqs, req(abs, true))
	}
	holder := abs
	if abs != rootDir {
		holder = filepath.Dir(abs)
	}
	for holder != rootDir && !exists(holder) {
		holder = filepath.Dir(holder)
	}
	reqs = append(reqs, req(holder, true))
	for dir := holder; filepath.Dir(dir) != dir; {
		dir = filepath.Dir(dir)
		reqs = append(reqs, req(dir, false))
	}
	return reqs
}
