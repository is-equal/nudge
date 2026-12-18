package fsops

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

// projectKey names the state directory of a project: the hash of its sorted real root paths, so
// two projects never share backups or a lock, and two servers on the same roots do.
func projectKey(roots []string) string {
	sorted := slices.Sorted(slices.Values(roots))
	sum := sha256.Sum256([]byte(strings.Join(sorted, "\n")))
	return hex.EncodeToString(sum[:])[:16]
}

// acquire polls try until it holds the lock or ctx ends, so the wait respects the call's context.
func acquire(ctx context.Context, try func() (release func(), held bool, err error)) (func(), error) {
	for wait := time.Millisecond; ; wait = min(wait*2, 20*time.Millisecond) {
		release, held, err := try()
		if err != nil || held {
			return release, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(wait):
		}
	}
}

// lockReq asks for the lock of one folder, shared or exclusive. A folder inside a root is opened
// through the os.Root handle that the writes use, so the locked folder is the one written to even
// if the root folder was moved; path is for messages and for the folders above the root.
type lockReq struct {
	root      *os.Root
	rel       string
	path      string
	exclusive bool
	// optional folders are ancestors above the root of this server: they are locked when they can be
	// opened, and skipped when they cannot.
	optional bool
}

// parent is the request for the folder above, which is where an unreadable folder falls back to.
func (r lockReq) parent() lockReq {
	up := lockReq{path: filepath.Dir(r.path), exclusive: true}
	if r.root != nil && r.rel != "." {
		up.root, up.rel = r.root, filepath.Dir(r.rel)
	}
	return up
}

// held is a folder that the call has opened, with the strongest mode it needs.
type held struct {
	h         *dirHandle
	exclusive bool
}

// sigEntry is what the call knows of one requested folder without opening it.
type sigEntry struct {
	path      string
	exclusive bool
	optional  bool
	id        dirID
	exists    bool
}

const maxLockAttempts = 100

// lockDirs takes the OS locks of the folders that a call touches, as hierarchical reader-writer
// locks: shared on every ancestor, exclusive on the folder that holds a changed entry and on a
// changed entry that is a folder. A writer inside D/sub so holds a shared lock on D, and a move or
// a delete of D, which needs D exclusively, waits for it, also when the two servers have nested
// roots or different state directories. Requests are merged per folder by file identity, upgraded to
// exclusive when any needs it, and taken in the order of that identity, which does not depend on
// names or on case, so two calls never deadlock and one call never waits for itself. After the
// locks are held, the requests are worked out again and compared with the first ones, folder by
// folder and by identity, without opening anything; if a folder vanished, was replaced or a new one
// is needed, everything is released and the call starts again. One descriptor per folder is the
// only cost. The wait follows ctx. The OS frees the locks when the process dies.
//
// turnstile is a file outside the project that every call takes for the time it takes its set.
// Without it, writers that overlap on a shared ancestor would keep a mover of that ancestor
// waiting for ever; with it, new writers queue behind the mover and it waits only for the writers
// that already hold the folder. A call never waits for the turnstile while it holds a folder lock,
// so the turnstile cannot make a deadlock. It orders the calls that use the same state directory.
func lockDirs(ctx context.Context, reqs func() []lockReq, turnstile string) (func(), error) {
	if turnstile != "" {
		unturn, err := lockFileAt(ctx, turnstile)
		if err != nil {
			return nil, err
		}
		defer unturn()
	}
	for attempt := 0; attempt < maxLockAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		first := reqs()
		sig, again := signatureOf(first)
		if again {
			time.Sleep(time.Millisecond)
			continue
		}
		set, again, err := openSet(first)
		if err != nil {
			return nil, err
		}
		if again {
			time.Sleep(time.Millisecond)
			continue
		}
		release, err := lockSet(ctx, set)
		if err != nil {
			return nil, err
		}
		if now, again := signatureOf(reqs()); !again && slices.Equal(sig, now) {
			return release, nil
		}
		release()
	}
	return nil, errors.New("the folders of the call keep changing")
}

// signatureOf lists the requests with the identity of each folder, sorted. again is true when a
// required folder does not exist.
func signatureOf(reqs []lockReq) (sig []sigEntry, again bool) {
	for _, r := range reqs {
		id, err := statDir(r)
		switch {
		case err == nil:
			sig = append(sig, sigEntry{r.path, r.exclusive, r.optional, id, true})
		case r.optional || errors.Is(err, fs.ErrPermission):
			sig = append(sig, sigEntry{path: r.path, exclusive: r.exclusive, optional: r.optional})
		default:
			return nil, true
		}
	}
	slices.SortFunc(sig, func(a, b sigEntry) int {
		return cmp.Or(strings.Compare(a.path, b.path), cmp.Compare(b2i(a.exclusive), b2i(b.exclusive)))
	})
	return sig, false
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// openSet opens every requested folder and merges the requests by identity. A folder that cannot be
// read is replaced by its nearest readable ancestor, locked exclusively, which is coarser and
// safe. again is true when a folder vanished, so that the caller works out the set again.
func openSet(reqs []lockReq) (set map[dirID]*held, again bool, err error) {
	set = map[dirID]*held{}
	for _, r := range reqs {
		h, exclusive, vanished, err := openReq(r)
		switch {
		case err != nil:
			closeSet(set)
			return nil, false, err
		case vanished:
			closeSet(set)
			return nil, true, nil
		case h == nil:
			continue
		}
		if cur, ok := set[h.id]; ok {
			cur.exclusive = cur.exclusive || exclusive
			h.close()
			continue
		}
		set[h.id] = &held{h: h, exclusive: exclusive}
	}
	return set, false, nil
}

func openReq(r lockReq) (h *dirHandle, exclusive, vanished bool, err error) {
	exclusive = r.exclusive
	for {
		h, err = openDir(r)
		switch {
		case err == nil:
			return h, exclusive, false, nil
		case errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR):
			return nil, false, !r.optional, nil
		case r.optional:
			return nil, false, false, nil
		case errors.Is(err, fs.ErrPermission) && filepath.Dir(r.path) != r.path:
			r, exclusive = r.parent(), true
		default:
			return nil, false, false, err
		}
	}
}

// lockSet takes the locks in the order of the identity of the folders.
func lockSet(ctx context.Context, set map[dirID]*held) (func(), error) {
	ids := make([]dirID, 0, len(set))
	for id := range set {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(a, b dirID) int {
		return cmp.Or(cmp.Compare(a.a, b.a), cmp.Compare(a.b, b.b), cmp.Compare(a.c, b.c))
	})
	taken := 0
	release := func() {
		for _, id := range ids[:taken] {
			set[id].h.release()
		}
		for _, id := range ids[taken:] {
			set[id].h.close()
		}
	}
	for _, id := range ids {
		h := set[id]
		_, err := acquire(ctx, func() (func(), bool, error) {
			ok, err := h.h.tryLock(h.exclusive)
			return nil, ok, err
		})
		if err != nil {
			release()
			return nil, err
		}
		taken++
	}
	return release, nil
}

func closeSet(set map[dirID]*held) {
	for _, h := range set {
		h.h.close()
	}
}

// lockProject takes the lock of the state directory, which guards what lives there: the backups
// and their pruning.
func lockProject(ctx context.Context, dir string) (release func(), err error) {
	return lockFileAt(ctx, filepath.Join(dir, "lock"))
}

// lockFileAt takes an exclusive lock on a file that it creates, with its folder.
func lockFileAt(ctx context.Context, path string) (release func(), err error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	rel, err := acquire(ctx, func() (func(), bool, error) {
		held, err := tryLock(file)
		return func() { unlock(file) }, held, err
	})
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	return func() { rel(); _ = file.Close() }, nil
}
