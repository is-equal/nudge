package fsops

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/is-equal/nudge/internal/contract"
)

const (
	maxBackupFiles = 1000
	maxBackupBytes = 50 << 20
)

var backupIDPattern = regexp.MustCompile(`^bk_[A-Za-z0-9_]+$`)

// manifest describes one backup. A restore treats it as untrusted, because a person or a
// program may have edited the file in the state directory.
type manifest struct {
	ID          string        `json:"id"`
	Label       string        `json:"label,omitempty"`
	OperationID string        `json:"operation_id,omitempty"`
	Created     time.Time     `json:"created"`
	Files       int           `json:"files"`
	Bytes       int64         `json:"bytes"`
	Entries     []backupEntry `json:"entries"`
}

type backupEntry struct {
	Root    string `json:"root"`
	Rel     string `json:"rel"`
	Existed bool   `json:"existed"`
	Type    string `json:"type,omitempty"`
	Mode    uint32 `json:"mode,omitempty"`
	SHA256  string `json:"sha256,omitempty"`
	Blob    string `json:"blob,omitempty"`
	Target  string `json:"target,omitempty"`
	// Sealed is the state of a directory or an absent path right after the apply that made this
	// backup. A restore that finds the same state deletes only what that call made, which is an
	// undo and needs no permission. A backup that was not made by an apply has no seal.
	Sealed string `json:"sealed,omitempty"`
}

// backupStore keeps the backups and the lock of one project under <state-dir>/<project key>,
// outside every root. It opens the directory on first use, so a read-only server never creates it.
type backupStore struct {
	stateDir string
	key      string
	mu       sync.Mutex
	root     *os.Root
}

func newBackupStore(stateDir, key string) *backupStore {
	return &backupStore{stateDir: stateDir, key: key}
}

// projectDir is the state directory of the project. An empty --state-dir falls back to a new
// temporary directory, which only a write creates.
func (b *backupStore) projectDir(create bool) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.stateDir == "" {
		if !create {
			return "", fs.ErrNotExist
		}
		dir, err := os.MkdirTemp("", "filesystem-mcp-")
		if err != nil {
			return "", err
		}
		b.stateDir = dir
	}
	return filepath.Join(b.stateDir, b.key), nil
}

func (b *backupStore) open(create bool) (*os.Root, error) {
	project, err := b.projectDir(create)
	if err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.root != nil {
		return b.root, nil
	}
	dir := filepath.Join(project, "backups")
	if create {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
	}
	r, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	b.root = r
	return r, nil
}

func newBackupID() string {
	now := time.Now().UTC()
	return fmt.Sprintf("bk_%s%06dZ_%s", now.Format("20060102T150405"), now.Nanosecond()/1000, randomHex(4))
}

// snapshot saves the current state of the targets. A target that does not exist is saved as
// absent, so a restore removes what a change created. The result is the saved manifest.
func (f *server) snapshot(targets []loc, label, operationID string) (manifest, *contract.Error) {
	root, err := f.backups.open(true)
	if err != nil {
		return manifest{}, contract.Errorf(contract.InternalError, "the backup directory cannot be opened: %v", err)
	}
	m := manifest{ID: newBackupID(), Label: label, OperationID: operationID, Created: time.Now().UTC()}
	seen := map[string]bool{}
	blobs := map[string][]byte{}
	for _, t := range targets {
		if e := f.collect(&m, t, seen, blobs); e != nil {
			return manifest{}, e
		}
	}
	if e := f.persist(root, m, blobs); e != nil {
		return manifest{}, e
	}
	f.prune(root, m.ID)
	return m, nil
}

func (f *server) persist(root *os.Root, m manifest, blobs map[string][]byte) *contract.Error {
	fail := func(err error) *contract.Error {
		_ = root.RemoveAll(m.ID)
		return contract.Errorf(contract.InternalError, "the backup cannot be written: %v", err)
	}
	if err := root.MkdirAll(path.Join(m.ID, "blobs"), 0o700); err != nil {
		return fail(err)
	}
	for name, data := range blobs {
		if err := root.WriteFile(path.Join(m.ID, "blobs", name), data, 0o600); err != nil {
			return fail(err)
		}
	}
	body, _ := json.MarshalIndent(m, "", "  ")
	if err := root.WriteFile(path.Join(m.ID, "manifest.json"), body, 0o600); err != nil {
		return fail(err)
	}
	return nil
}

func (f *server) collect(m *manifest, t loc, seen map[string]bool, blobs map[string][]byte) *contract.Error {
	if seen[t.key()] {
		return nil
	}
	seen[t.key()] = true
	st, err := t.root.Lstat(t.rel)
	if err != nil {
		if !isMissing(err) {
			return fsError(err, f.display(t))
		}
		m.Entries = append(m.Entries, backupEntry{Root: t.dir, Rel: f.topMissing(t).rel})
		return nil
	}
	e := backupEntry{Root: t.dir, Rel: t.rel, Existed: true, Mode: uint32(st.Mode().Perm())}
	switch in := infoOf(st); in.kind {
	case kindDir:
		e.Type = "dir"
		m.Entries = append(m.Entries, e)
		return f.collectChildren(m, t, seen, blobs)
	case kindSymlink:
		e.Type = "symlink"
		e.Target, _ = t.root.Readlink(t.rel)
		m.Entries = append(m.Entries, e)
		return nil
	case kindFile:
		return f.collectFile(m, e, t, st.Size(), blobs)
	}
	return contract.Errorf(contract.UnsupportedContent, "the path is not a regular file, directory or symlink, so it cannot be backed up").On(f.display(t))
}

func (f *server) collectChildren(m *manifest, t loc, seen map[string]bool, blobs map[string][]byte) *contract.Error {
	names, err := diskWorld{}.readdir(t)
	if err != nil {
		return fsError(err, f.display(t))
	}
	for _, name := range names {
		if e := f.collect(m, t.child(name), seen, blobs); e != nil {
			return e
		}
	}
	return nil
}

func (f *server) collectFile(m *manifest, e backupEntry, t loc, size int64, blobs map[string][]byte) *contract.Error {
	if m.Files+1 > maxBackupFiles || m.Bytes+size > maxBackupBytes {
		return limited("the backup would be too large", fmt.Sprintf("%d files and %d MiB per backup", maxBackupFiles, maxBackupBytes>>20), "", "back up fewer paths or a smaller directory in each call").On(f.display(t))
	}
	data, err := readRegular(t)
	if err != nil {
		return fsError(err, f.display(t))
	}
	e.Type, e.SHA256, e.Blob = "file", sha(data), strconv.Itoa(len(blobs))
	blobs[e.Blob] = data
	m.Files++
	m.Bytes += int64(len(data))
	m.Entries = append(m.Entries, e)
	return nil
}

// topMissing returns the highest ancestor of l that does not exist, or l itself when only l is
// missing, so that removing it removes every directory that a change had to create.
func (f *server) topMissing(l loc) loc {
	top := l
	for !top.isRoot() {
		parent := top.parent()
		if _, err := parent.root.Lstat(parent.rel); err == nil || !isMissing(err) {
			break
		}
		top = parent
	}
	return top
}

// prune removes a backup when any one of three rules holds: it is beyond the newest --backup-keep,
// it is older than --backup-max-age, or the backups of the project total more than
// --backup-max-bytes, in which case the oldest go first. The backup of the call in progress, keep,
// is never removed, even when it alone is over the size cap. The id starts with its UTC timestamp,
// which gives the age.
func (f *server) prune(root *os.Root, keep string) {
	var left []string // newest first
	for i, id := range f.backupIDs(root) {
		if id != keep && (i >= f.opts.BackupKeep || time.Since(backupTime(id)) > f.opts.BackupMaxAge) {
			_ = root.RemoveAll(id)
			continue
		}
		left = append(left, id)
	}
	sizes := make([]int64, len(left))
	var total int64
	for i, id := range left {
		m, _ := f.loadManifest(root, id)
		sizes[i] = m.Bytes
		total += m.Bytes
	}
	for i := len(left) - 1; i >= 0 && total > f.opts.BackupMaxBytes; i-- {
		if left[i] != keep {
			_ = root.RemoveAll(left[i])
			total -= sizes[i]
		}
	}
}

// backupTime reads the time in a backup id; an id that does not parse counts as old.
func backupTime(id string) time.Time {
	stamp, _, _ := strings.Cut(strings.TrimPrefix(id, "bk_"), "_")
	t, err := time.Parse("20060102T150405.000000Z", stamp[:min(len(stamp), 15)]+"."+stamp[min(len(stamp), 15):])
	if err != nil {
		return time.Time{}
	}
	return t
}

// backupIDs lists the backup ids, newest first. The id starts with its UTC timestamp.
func (f *server) backupIDs(root *os.Root) []string {
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return nil
	}
	var ids []string
	for _, e := range entries {
		if e.IsDir() && backupIDPattern.MatchString(e.Name()) {
			ids = append(ids, e.Name())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(ids)))
	return ids
}

func (f *server) loadManifest(root *os.Root, id string) (manifest, *contract.Error) {
	var m manifest
	if !backupIDPattern.MatchString(id) {
		return m, contract.Errorf(contract.InvalidArgument, "backup_id is not valid")
	}
	body, err := root.ReadFile(path.Join(id, "manifest.json"))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return m, contract.Errorf(contract.ResourceNotFound, "there is no backup %s; list the backups with filesystem_list_backups", id)
		}
		return m, contract.Errorf(contract.InternalError, "the backup cannot be read: %v", err)
	}
	if err := json.Unmarshal(body, &m); err != nil {
		return m, contract.Errorf(contract.InternalError, "the manifest of backup %s is damaged", id)
	}
	m.ID = id
	return m, nil
}

// restorable is a manifest entry that passed validation, with its blob loaded.
type restorable struct {
	entry backupEntry
	at    loc
	data  []byte
}

// validate resolves every entry through the roots again and checks every blob against its hash.
// Nothing is written before all entries pass.
func (f *server) validate(ac *access, root *os.Root, m manifest, only []loc, guardGit bool) ([]restorable, *contract.Error) {
	var out []restorable
	for _, e := range m.Entries {
		if !filepath.IsLocal(e.Rel) && e.Rel != "." {
			return nil, contract.Errorf(contract.PathNotAllowed, "the backup holds a path that leaves its root: %q", e.Rel)
		}
		at, perr := f.locate(ac, filepath.Join(e.Root, e.Rel), e.Root)
		if perr != nil || at.dir != filepath.Clean(e.Root) {
			return nil, contract.Errorf(contract.PathNotAllowed, "the backup holds a path outside the allowed roots: %q", e.Rel)
		}
		if len(only) > 0 && !within(at, only) {
			continue
		}
		if e := f.guardLoc(at, guardGit); e != nil {
			return nil, e
		}
		r := restorable{entry: e, at: at}
		if e.Existed && e.Type == "file" {
			if !backupBlobPattern.MatchString(e.Blob) {
				return nil, contract.Errorf(contract.InvalidState, "the backup holds a bad blob name for %q", e.Rel)
			}
			data, err := root.ReadFile(path.Join(m.ID, "blobs", e.Blob))
			if err != nil || sha(data) != e.SHA256 {
				return nil, contract.Errorf(contract.InvalidState, "the stored content of %q is missing or does not match its hash", e.Rel)
			}
			r.data = data
		}
		out = append(out, r)
	}
	if e := f.refuseBelowSymlinkEntries(out); e != nil {
		return nil, e
	}
	if guardGit {
		if e := f.guardRestoreLookalike(out); e != nil {
			return nil, e
		}
	}
	return out, nil
}

// refuseBelowSymlinkEntries rejects a manifest that holds a symlink and also an entry below it,
// because restoring the first would make the second land wherever the link points.
func (f *server) refuseBelowSymlinkEntries(items []restorable) *contract.Error {
	links := map[string]bool{}
	for _, it := range items {
		if it.entry.Existed && it.entry.Type == "symlink" {
			links[it.at.key()] = true
		}
	}
	for _, it := range items {
		for p := it.at; !p.isRoot(); {
			p = p.parent()
			if links[p.key()] {
				return contract.Errorf(contract.PathNotAllowed, "the backup holds an entry below a symlink, so it is not restored").On(f.display(it.at))
			}
		}
	}
	return nil
}

var backupBlobPattern = regexp.MustCompile(`^[0-9]+$`)

func within(l loc, only []loc) bool {
	for _, o := range only {
		if l.within(o) {
			return true
		}
	}
	return false
}

// restoreEntries puts the files back and keeps going after an entry fails, so one bad entry does
// not leave the rest undone. It first restores what existed, and only when all of that worked it
// removes what the backup records as absent and trims what a restored directory holds extra.
// Because of that order, a failed restore of a moved directory never deletes its new copy.
// An entry that already is as the backup holds it counts as restored and is not written, so a file
// in a folder without write permission, which no change could touch either, is no failure.
func (f *server) restoreEntries(items []restorable) (restored, deleted int, errs []*contract.Error) {
	w := diskWorld{}
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if ra, rb := restoreRank(a.entry), restoreRank(b.entry); ra != rb {
			return ra < rb
		}
		return len(a.at.rel) < len(b.at.rel)
	})
	var recreated []restorable
	for _, it := range items {
		if !it.entry.Existed {
			continue
		}
		var err error
		if e := f.guardSymlinks(it.at); e != nil {
			errs = append(errs, e)
			continue
		}
		if asSaved(it) {
			restored++
			continue
		}
		switch it.entry.Type {
		case "dir":
			var created bool
			if created, err = f.restoreDir(it.at); created {
				recreated = append(recreated, it)
			}
		case "symlink":
			err = w.symlink(it.entry.Target, it.at)
		default:
			err = f.restoreFile(it)
		}
		if err != nil {
			errs = append(errs, fsError(err, f.display(it.at)))
			continue
		}
		restored++
	}
	if len(errs) > 0 {
		return restored, 0, errs
	}
	errs = f.trimExtras(items)
	for _, it := range items {
		if it.entry.Existed {
			continue
		}
		if err := w.removeAll(it.at); err != nil {
			errs = append(errs, fsError(err, f.display(it.at)))
			continue
		}
		deleted++
	}
	// Last and deepest first, because a folder without write permission takes no entry any more.
	for _, it := range slices.Backward(recreated) {
		if err := restoreDirMode(it); err != nil {
			errs = append(errs, fsError(err, f.display(it.at)))
		}
	}
	return restored, deleted, errs
}

// restoreDirMode gives a folder that the restore made again the permission bits it had. The setgid
// bit that it took from its parent stays.
func restoreDirMode(it restorable) error {
	st, err := it.at.root.Lstat(it.at.rel)
	if err != nil {
		return err
	}
	want := fs.FileMode(it.entry.Mode) & fs.ModePerm
	if want == 0 || st.Mode().Perm() == want {
		return nil
	}
	return it.at.root.Chmod(it.at.rel, want|st.Mode()&fs.ModeSetgid)
}

// asSaved reports whether a file or a symlink on the disk is exactly the entry of the backup: the
// kind, the content or the target, and the permission bits of a file.
func asSaved(it restorable) bool {
	w := diskWorld{}
	st, err := w.stat(it.at)
	if err != nil {
		return false
	}
	switch {
	case it.entry.Type == "file" && st.kind == kindFile:
		if st.size != int64(len(it.data)) || st.mode.Perm() != fs.FileMode(it.entry.Mode)&fs.ModePerm {
			return false
		}
		data, err := w.read(it.at)
		return err == nil && bytes.Equal(data, it.data)
	case it.entry.Type == "symlink" && st.kind == kindSymlink:
		target, err := w.readlink(it.at)
		return err == nil && target == it.entry.Target
	}
	return false
}

func restoreRank(e backupEntry) int {
	switch {
	case !e.Existed:
		return 2
	case e.Type == "dir":
		return 0
	}
	return 1
}

// restoreDir makes the folder when it is missing or something else took its place.
func (f *server) restoreDir(at loc) (created bool, err error) {
	w := diskWorld{}
	if st, err := w.stat(at); err == nil {
		if st.kind == kindDir {
			return false, nil
		}
		if err := w.removeAll(at); err != nil {
			return false, err
		}
	}
	err = w.mkdirAll(at)
	return err == nil, err
}

func (f *server) restoreFile(it restorable) error {
	w := diskWorld{}
	if st, err := w.stat(it.at); err == nil && st.kind == kindDir {
		if err := w.removeAll(it.at); err != nil {
			return err
		}
	}
	return w.write(it.at, it.data, fs.FileMode(it.entry.Mode)&fs.ModePerm)
}

// trimExtras removes what a restored directory holds and the backup does not list.
func (f *server) trimExtras(items []restorable) (errs []*contract.Error) {
	w := diskWorld{}
	listed := map[string]bool{}
	for _, it := range items {
		if it.entry.Existed {
			listed[it.at.key()] = true
		}
	}
	for _, it := range items {
		if !it.entry.Existed || it.entry.Type != "dir" {
			continue
		}
		names, err := w.readdir(it.at)
		if err != nil {
			errs = append(errs, fsError(err, f.display(it.at)))
			continue
		}
		for _, name := range names {
			if c := it.at.child(name); !listed[c.key()] {
				if err := w.removeAll(c); err != nil {
					errs = append(errs, fsError(err, f.display(c)))
				}
			}
		}
	}
	return errs
}

// restoreDeletesTree returns the first directory with content that the restore would delete and
// that the backup did not hold: a path the backup records as absent, or an entry of a restored
// directory that the backup does not list. A direct recursive delete needs --allow-destructive, so
// a restore of a backup that the agent made of a path it later filled must need it too. The
// exception is the undo of a whole apply with nothing changed since: every seal still matches.
// A restore of some paths of a backup is not that undo, because the other paths stay as they are.
func (f *server) restoreDeletesTree(items []restorable, whole bool) *loc {
	w := diskWorld{}
	wholeUndo := whole && f.allStillSealed(items)
	sealed := func(it restorable) bool { return wholeUndo && f.stillSealed(it) }
	listed := map[string]bool{}
	for _, it := range items {
		if it.entry.Existed {
			listed[it.at.key()] = true
		}
	}
	full := func(l loc) bool {
		if st, err := w.stat(l); err != nil || st.kind != kindDir {
			return false
		}
		names, err := w.readdir(l)
		return err != nil || len(names) > 0
	}
	for _, it := range items {
		at := it.at
		if !it.entry.Existed && full(at) && !sealed(it) {
			return &at
		}
		if !it.entry.Existed || it.entry.Type != "dir" || sealed(it) {
			continue
		}
		names, _ := w.readdir(at)
		for _, name := range names {
			if c := at.child(name); !listed[c.key()] && full(c) {
				return &c
			}
		}
	}
	return nil
}

// allStillSealed is true when every sealed entry is in the state its apply left it.
func (f *server) allStillSealed(items []restorable) bool {
	for _, it := range items {
		if it.entry.Sealed != "" && !f.stillSealed(it) {
			return false
		}
	}
	return true
}

// stillSealed reports whether the entry's path is in the state its apply left it.
func (f *server) stillSealed(it restorable) bool {
	if it.entry.Sealed == "" || it.entry.Sealed == treeTooLarge {
		return false
	}
	state, e := f.stateOf(it.at, true)
	return e == nil && state == it.entry.Sealed
}

// seal records the state that the directories and the absent paths of a backup have after the
// apply, so that undoing that apply needs no permission as long as nothing changed.
func (f *server) seal(ac *access, id string) {
	root, err := f.backups.open(true)
	if err != nil {
		return
	}
	m, e := f.loadManifest(root, id)
	if e != nil {
		return
	}
	for i, en := range m.Entries {
		if en.Existed && en.Type != "dir" {
			continue
		}
		at, perr := f.locate(ac, filepath.Join(en.Root, en.Rel), en.Root)
		if perr != nil {
			continue
		}
		if state, e := f.stateOf(at, true); e == nil && state != "absent" {
			m.Entries[i].Sealed = state
		}
	}
	body, _ := json.MarshalIndent(m, "", "  ")
	_ = root.WriteFile(path.Join(id, "manifest.json"), body, 0o600)
}
