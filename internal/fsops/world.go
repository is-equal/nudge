package fsops

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type kind string

const (
	kindFile    kind = "file"
	kindDir     kind = "dir"
	kindSymlink kind = "symlink"
	kindOther   kind = "other"
)

type info struct {
	kind    kind
	mode    fs.FileMode
	size    int64
	modTime time.Time
}

func infoOf(fi fs.FileInfo) info {
	k := kindOther
	switch {
	case fi.Mode()&fs.ModeSymlink != 0:
		k = kindSymlink
	case fi.IsDir():
		k = kindDir
	case fi.Mode().IsRegular():
		k = kindFile
	}
	return info{kind: k, mode: fi.Mode(), size: fi.Size(), modTime: fi.ModTime()}
}

// world is the file system as the change operations see it. diskWorld changes the disk. memWorld
// keeps the changes in memory, so a preview runs the same code as an apply and writes nothing.
type world interface {
	stat(l loc) (info, error)
	read(l loc) ([]byte, error)
	readdir(l loc) ([]string, error)
	readlink(l loc) (string, error)
	symlink(target string, l loc) error
	write(l loc, data []byte, mode fs.FileMode) error
	mkdirAll(l loc) error
	rename(from, to loc) error
	remove(l loc) error
	removeAll(l loc) error
}

type diskWorld struct{}

func (diskWorld) stat(l loc) (info, error) {
	fi, err := l.root.Lstat(l.rel)
	if err != nil {
		return info{}, err
	}
	return infoOf(fi), nil
}

func (diskWorld) read(l loc) ([]byte, error) { return readRegular(l) }

func (diskWorld) readdir(l loc) ([]string, error) {
	entries, err := fs.ReadDir(l.root.FS(), l.fsPath())
	if err != nil {
		return nil, err
	}
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.Name()
	}
	return names, nil
}

func (diskWorld) readlink(l loc) (string, error) { return l.root.Readlink(l.rel) }

// symlink stores the target as text. Following the link later stays inside the root, because
// every access goes through os.Root.
func (diskWorld) symlink(target string, l loc) error {
	if err := l.root.MkdirAll(l.parent().rel, 0o755); err != nil {
		return err
	}
	if _, err := l.root.Lstat(l.rel); err == nil {
		if err := l.root.RemoveAll(l.rel); err != nil {
			return err
		}
	}
	return l.root.Symlink(target, l.rel)
}

func (diskWorld) mkdirAll(l loc) error { return l.root.MkdirAll(l.rel, 0o755) }

func (diskWorld) rename(from, to loc) error {
	if err := to.root.MkdirAll(to.parent().rel, 0o755); err != nil {
		return err
	}
	return from.root.Rename(from.rel, to.rel)
}

func (diskWorld) remove(l loc) error { return l.root.Remove(l.rel) }
func (diskWorld) removeAll(l loc) error {
	if err := l.root.RemoveAll(l.rel); err != nil && !isMissing(err) {
		return err
	}
	return nil
}

// write replaces the file in one step: it writes a temp file next to it and renames it onto the
// target, so a reader never sees half a file.
func (diskWorld) write(l loc, data []byte, mode fs.FileMode) (err error) {
	dir := l.parent()
	if err := l.root.MkdirAll(dir.rel, 0o755); err != nil {
		return err
	}
	name := l.base()
	if len(name) > 100 {
		name = name[:100]
	}
	tmp := filepath.Join(dir.rel, "."+name+".nudge-tmp-"+randomHex(6))
	file, err := l.root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			file.Close()
			_ = l.root.Remove(tmp)
		}
	}()
	if _, err = file.Write(data); err != nil {
		return err
	}
	if err = file.Sync(); err != nil {
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	if err = l.root.Chmod(tmp, mode); err != nil {
		return err
	}
	return l.root.Rename(tmp, l.rel)
}

// onode is one change in memory. gone hides the path and everything below it. opaque hides what
// the disk holds below a directory that the preview removed and made again.
type onode struct {
	kind   kind
	gone   bool
	opaque bool
	data   []byte
	mode   fs.FileMode
}

type memWorld struct {
	disk    diskWorld
	overlay map[string]*onode
}

func newMemWorld() *memWorld { return &memWorld{overlay: map[string]*onode{}} }

var errNotDir = errors.New("not a directory")

// lookup finds what the overlay says about l: its own node, or the node of the nearest ancestor
// that hides the disk.
func (m *memWorld) lookup(l loc) (own *onode, hidden bool) {
	if n, ok := m.overlay[l.key()]; ok {
		return n, false
	}
	for p := l; !p.isRoot(); {
		p = p.parent()
		if n, ok := m.overlay[p.key()]; ok && (n.gone || n.opaque) {
			return nil, true
		}
	}
	return nil, false
}

func (m *memWorld) stat(l loc) (info, error) {
	n, hidden := m.lookup(l)
	switch {
	case hidden:
		return info{}, fs.ErrNotExist
	case n == nil:
		return m.disk.stat(l)
	case n.gone:
		return info{}, fs.ErrNotExist
	case n.kind == kindDir:
		return info{kind: kindDir, mode: fs.ModeDir | 0o755}, nil
	case n.kind == kindSymlink:
		return info{kind: kindSymlink, mode: fs.ModeSymlink | 0o777}, nil
	}
	return info{kind: kindFile, mode: n.mode, size: int64(len(n.data))}, nil
}

func (m *memWorld) readlink(l loc) (string, error) {
	n, hidden := m.lookup(l)
	switch {
	case hidden || (n != nil && n.gone):
		return "", fs.ErrNotExist
	case n == nil:
		return m.disk.readlink(l)
	case n.kind != kindSymlink:
		return "", errors.New("not a symlink")
	}
	return string(n.data), nil
}

func (m *memWorld) symlink(target string, l loc) error {
	if err := m.mkdirAll(l.parent()); err != nil {
		return err
	}
	m.overlay[l.key()] = &onode{kind: kindSymlink, data: []byte(target)}
	return nil
}

func (m *memWorld) read(l loc) ([]byte, error) {
	n, hidden := m.lookup(l)
	switch {
	case hidden || (n != nil && n.gone):
		return nil, fs.ErrNotExist
	case n == nil:
		return m.disk.read(l)
	case n.kind == kindDir:
		return nil, errors.New("is a directory")
	}
	return slices.Clone(n.data), nil
}

func (m *memWorld) readdir(l loc) ([]string, error) {
	n, hidden := m.lookup(l)
	if hidden || (n != nil && n.gone) {
		return nil, fs.ErrNotExist
	}
	set := map[string]bool{}
	if n == nil || !n.opaque {
		if names, err := m.disk.readdir(l); err == nil {
			for _, name := range names {
				set[name] = true
			}
		} else if n == nil {
			return nil, err
		}
	}
	for _, o := range m.overlayChildren(l) {
		set[o.name] = !o.node.gone
	}
	var names []string
	for name, ok := range set {
		if ok {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names, nil
}

type child struct {
	name string
	node *onode
}

func (m *memWorld) overlayChildren(l loc) []child {
	var out []child
	for key, n := range m.overlay {
		dir, rel, _ := strings.Cut(key, "\x00")
		if dir != l.dir || rel == "." || filepath.Dir(rel) != l.rel {
			continue
		}
		out = append(out, child{filepath.Base(rel), n})
	}
	return out
}

func (m *memWorld) write(l loc, data []byte, mode fs.FileMode) error {
	if err := m.mkdirAll(l.parent()); err != nil {
		return err
	}
	m.overlay[l.key()] = &onode{kind: kindFile, data: slices.Clone(data), mode: mode}
	return nil
}

func (m *memWorld) mkdirAll(l loc) error {
	st, err := m.stat(l)
	if err == nil {
		if st.kind != kindDir {
			return errNotDir
		}
		return nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if !l.isRoot() {
		if err := m.mkdirAll(l.parent()); err != nil {
			return err
		}
	}
	m.overlay[l.key()] = &onode{kind: kindDir, opaque: true}
	return nil
}

func (m *memWorld) rename(from, to loc) error {
	if err := m.mkdirAll(to.parent()); err != nil {
		return err
	}
	if err := m.copyTree(from, to); err != nil {
		return err
	}
	return m.removeAll(from)
}

func (m *memWorld) copyTree(from, to loc) error {
	st, err := m.stat(from)
	if err != nil {
		return err
	}
	if st.kind == kindSymlink {
		target, err := m.readlink(from)
		if err != nil {
			return err
		}
		return m.symlink(target, to)
	}
	if st.kind != kindDir {
		data, err := m.read(from)
		if err != nil {
			return err
		}
		return m.write(to, data, st.mode.Perm())
	}
	if err := m.mkdirAll(to); err != nil {
		return err
	}
	names, err := m.readdir(from)
	if err != nil {
		return err
	}
	for _, name := range names {
		if err := m.copyTree(from.child(name), to.child(name)); err != nil {
			return err
		}
	}
	return nil
}

func (m *memWorld) remove(l loc) error {
	st, err := m.stat(l)
	if err != nil {
		return err
	}
	if st.kind == kindDir {
		if names, _ := m.readdir(l); len(names) > 0 {
			return errors.New("directory not empty")
		}
	}
	return m.removeAll(l)
}

func (m *memWorld) removeAll(l loc) error {
	for key := range m.overlay {
		dir, rel, _ := strings.Cut(key, "\x00")
		if dir == l.dir && (loc{dir: dir, rel: rel}).within(l) {
			delete(m.overlay, key)
		}
	}
	m.overlay[l.key()] = &onode{gone: true}
	return nil
}
