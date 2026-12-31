package gitops

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/is-equal/nudge/internal/contract"
)

// The backups of git_restore_files live in the state directory, outside every repository:
// <state-dir>/backups/<repository key>/<id>/ holds manifest.json and a copy of each file. A person
// removes them by deleting the folder, and nothing of them shows in the repository. They follow
// the rules of the backups of filesystem-mcp: an age, a count and a total size.
const backupsFolder = "backups"

var backupIDPattern = regexp.MustCompile(`^bk_[A-Za-z0-9_]+$`)

// backupManifest describes one backup. A restore treats it as untrusted, because a person or a
// program may have edited the file: a path is used only after the same checks as a path of a call,
// and the name of a copy comes from its position, never from the file.
type backupManifest struct {
	ID      string       `json:"id"`
	Created time.Time    `json:"created"`
	Repo    string       `json:"repo"`
	Head    string       `json:"head"`
	Bytes   int64        `json:"bytes"`
	Files   []backupFile `json:"files"`
}

type backupFile struct {
	Path string `json:"path"`
	// Existed is false for a path that had no file when the backup was made.
	Existed bool   `json:"existed"`
	Mode    uint32 `json:"mode,omitempty"`
	// Link is the target of a symbolic link, which has no copy.
	Link string `json:"link,omitempty"`
}

func newBackupID() string {
	now := time.Now().UTC()
	random := make([]byte, 4)
	_, _ = rand.Read(random)
	return fmt.Sprintf("bk_%s%06dZ_%s", now.Format("20060102T150405"), now.Nanosecond()/1000, hex.EncodeToString(random))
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

func (s *service) stateDir() string {
	if base := s.srv.Cfg.StateDir; base != "" {
		return base
	}
	return filepath.Join(os.TempDir(), fmt.Sprintf("nudge-%d", os.Getuid()), "git-mcp")
}

// backupDir is the folder of the backups of the repository.
func (r *repo) backupDir(ctx context.Context) string {
	return filepath.Join(r.s.stateDir(), backupsFolder, r.s.lockKey(ctx, r))
}

func copyName(i int) string { return path.Join("files", strconv.Itoa(i)) }

// saveBackup copies what the working tree has for paths into a new backup, and prunes the older
// ones. It changes nothing in the repository.
func (r *repo) saveBackup(ctx context.Context, head string, paths []string) (*backupManifest, *contract.Error) {
	fail := func(err error) (*backupManifest, *contract.Error) {
		return nil, contract.Errorf(contract.PermissionDenied, "could not save the backup in the state directory: %s", redact(err.Error()))
	}
	tree, err := os.OpenRoot(r.top)
	if err != nil {
		return fail(err)
	}
	defer tree.Close()
	m := &backupManifest{ID: newBackupID(), Created: time.Now().UTC(), Repo: r.top, Head: head}
	for _, p := range paths {
		f := backupFile{Path: p}
		info, err := tree.Lstat(filepath.FromSlash(p))
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			return fail(err)
		case info.Mode()&fs.ModeSymlink != 0:
			if f.Link, err = tree.Readlink(filepath.FromSlash(p)); err != nil {
				return fail(err)
			}
			f.Existed = true
		case info.Mode().IsRegular():
			f.Existed, f.Mode = true, uint32(info.Mode().Perm())
			m.Bytes += info.Size()
		default:
			return nil, contract.Errorf(contract.UnsupportedContent, "%s is not a file, so it has no backup", p).On(p)
		}
		m.Files = append(m.Files, f)
	}
	if m.Bytes > r.s.opts.BackupMaxBytes {
		return nil, contract.Errorf(contract.LimitExceeded, "the files have %d bytes, more than the %d of --backup-max-bytes, so they have no backup and nothing was changed; restore fewer files in a call", m.Bytes, r.s.opts.BackupMaxBytes)
	}
	dir := r.backupDir(ctx)
	if err := os.MkdirAll(filepath.Join(dir, m.ID, "files"), 0o700); err != nil {
		return fail(err)
	}
	store, err := os.OpenRoot(filepath.Join(dir, m.ID))
	if err != nil {
		return fail(err)
	}
	defer store.Close()
	for i, f := range m.Files {
		if !f.Existed || f.Link != "" {
			continue
		}
		if err := copyBetween(tree, filepath.FromSlash(f.Path), store, copyName(i), 0o600); err != nil {
			_ = os.RemoveAll(filepath.Join(dir, m.ID))
			return fail(err)
		}
	}
	// The manifest comes last: a folder without one is no backup.
	body, _ := json.MarshalIndent(m, "", "  ")
	if err := store.WriteFile("manifest.json", body, 0o600); err != nil {
		_ = os.RemoveAll(filepath.Join(dir, m.ID))
		return fail(err)
	}
	r.s.pruneBackups(dir, m.ID)
	return m, nil
}

func copyBetween(from *os.Root, src string, to *os.Root, dst string, mode fs.FileMode) error {
	in, err := from.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := to.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// loadBackup opens a backup of the repository. The caller closes the root.
func (r *repo) loadBackup(ctx context.Context, id string) (*backupManifest, *os.Root, *contract.Error) {
	if !backupIDPattern.MatchString(id) {
		return nil, nil, contract.Errorf(contract.InvalidArgument, "backup must be an id that git_restore_files returned, such as bk_20270101T120000000000Z_ab12cd34")
	}
	gone := contract.Errorf(contract.ResourceNotFound, "the repository has no backup %s; a backup is removed after %s, beyond the %d newest, or by the person", id, r.s.opts.BackupMaxAge, r.s.opts.BackupKeep).On(id)
	store, err := os.OpenRoot(filepath.Join(r.backupDir(ctx), id))
	if err != nil {
		return nil, nil, gone
	}
	body, err := store.ReadFile("manifest.json")
	m := &backupManifest{}
	if err != nil || json.Unmarshal(body, m) != nil {
		store.Close()
		return nil, nil, gone
	}
	return m, store, nil
}

// pruneBackups removes a backup of dir when it is older than --backup-max-age or beyond the newest
// --backup-keep, and then the oldest while the backups total more than --backup-max-bytes. It
// never removes keep. The id starts with its UTC timestamp, which gives the age and the order.
func (s *service) pruneBackups(dir, keep string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	var ids []string
	for _, e := range entries {
		if e.IsDir() && backupIDPattern.MatchString(e.Name()) {
			ids = append(ids, e.Name())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(ids)))
	var left []string
	for i, id := range ids {
		if id != keep && (i >= s.opts.BackupKeep || time.Since(backupTime(id)) > s.opts.BackupMaxAge) {
			_ = os.RemoveAll(filepath.Join(dir, id))
			continue
		}
		left = append(left, id)
	}
	sizes := make([]int64, len(left))
	var total int64
	for i, id := range left {
		m := backupManifest{}
		if body, err := os.ReadFile(filepath.Join(dir, id, "manifest.json")); err == nil {
			_ = json.Unmarshal(body, &m)
		}
		sizes[i] = m.Bytes
		total += m.Bytes
	}
	for i := len(left) - 1; i >= 0 && total > s.opts.BackupMaxBytes; i-- {
		if left[i] != keep {
			_ = os.RemoveAll(filepath.Join(dir, left[i]))
			total -= sizes[i]
		}
	}
}

// pruneOldBackups removes the backups of every repository that are past their age. It runs when
// the server starts, so a backup does not wait for the next one to be removed.
func (s *service) pruneOldBackups() {
	base := filepath.Join(s.stateDir(), backupsFolder)
	repos, err := os.ReadDir(base)
	if err != nil {
		return
	}
	for _, repo := range repos {
		dir := filepath.Join(base, repo.Name())
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if e.IsDir() && backupIDPattern.MatchString(e.Name()) && time.Since(backupTime(e.Name())) > s.opts.BackupMaxAge {
				_ = os.RemoveAll(filepath.Join(dir, e.Name()))
			}
		}
	}
}

// sameAsCopy reports whether the working tree has for a path what the backup has.
func sameAsCopy(tree *os.Root, f backupFile, store *os.Root, i int) bool {
	name := filepath.FromSlash(f.Path)
	info, err := tree.Lstat(name)
	if err != nil {
		return false
	}
	if f.Link != "" {
		target, err := tree.Readlink(name)
		return err == nil && target == f.Link
	}
	if !info.Mode().IsRegular() || uint32(info.Mode().Perm()) != f.Mode {
		return false
	}
	now, err1 := tree.ReadFile(name)
	then, err2 := store.ReadFile(copyName(i))
	return err1 == nil && err2 == nil && bytes.Equal(now, then)
}

// putBack writes the copy of a backup onto the path in the working tree.
func putBack(tree *os.Root, f backupFile, store *os.Root, i int) error {
	name := filepath.FromSlash(f.Path)
	if dir := filepath.Dir(name); dir != "." {
		if err := tree.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	if err := tree.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if f.Link != "" {
		return tree.Symlink(f.Link, name)
	}
	return copyBetween(store, copyName(i), tree, name, fs.FileMode(f.Mode).Perm())
}
