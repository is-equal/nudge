package fsops

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/is-equal/nudge/internal/contract"
)

// Git runs the code that a repository's hooks and config name, such as core.fsmonitor, on its
// next command. A tool that writes inside .git would so turn a file write into code execution.
// Every path that changes something goes through these checks.

func hasGitComponent(rel string) bool {
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		if contract.IsGitName(part) {
			return true
		}
	}
	return false
}

// readRefusal is the answer to a read of a path inside .git, where config can hold tokens.
func readRefusal(target string) *contract.Error {
	return contract.Errorf(contract.PathNotAllowed, "reading inside .git is not allowed, because .git/config can hold credentials; use git-mcp to read repository data").On(target)
}

// locateReadable is locate for a tool that reads: it refuses a path with a .git component.
func (f *server) locateReadable(ac *access, p string) (loc, *contract.Error) {
	l, e := f.locate(ac, p)
	switch {
	case e != nil:
		return loc{}, e
	case hasGitComponent(l.rel):
		return loc{}, readRefusal(f.display(l))
	}
	return l, nil
}

// skipped is true for a directory entry that a walk leaves out: any .git entry, always, and a
// directory named in excludes.
func skipped(d fs.DirEntry, excludes []string) bool {
	return contract.IsGitName(d.Name()) || (d.IsDir() && slices.Contains(excludes, d.Name()))
}

// skipEntry is what a walk returns for a skipped entry.
func skipEntry(d fs.DirEntry) error {
	if d.IsDir() {
		return fs.SkipDir
	}
	return nil
}

func gitRefusal(target string) *contract.Error {
	return contract.Errorf(contract.PathNotAllowed, "changes inside .git are not allowed; use git-mcp for repository operations").On(target)
}

// guardPaths refuses a change whose path or target has a .git component, lies inside a git
// directory such as a bare repository, or goes through a symlinked directory. The last check
// matters because os.Root follows symlinks that stay inside the root, so a link to .git/hooks
// would otherwise write there.
func (f *server) guardPaths(p planned) *contract.Error {
	for _, l := range p.touched() {
		if e := f.guardLoc(l, true); e != nil {
			return e
		}
	}
	return nil
}

// guardLoc checks one path. git is false for the rollback of the server's own backup.
func (f *server) guardLoc(l loc, git bool) *contract.Error {
	if e := f.guardSymlinks(l); e != nil {
		return e
	}
	if !git {
		return nil
	}
	if hasGitComponent(l.rel) || f.insideGitDir(l) {
		return gitRefusal(f.display(l))
	}
	return f.guardSecret(l)
}

// guardSymlinks refuses a path with a symlink among its parent directories. The last component
// keeps its own rules. It walks the path once from the root, one component at a time, and holds
// only the directory it is in, so its cost is linear in the depth of the path. A walk that looks
// at each prefix from the root again would be quadratic.
func (f *server) guardSymlinks(l loc) *contract.Error {
	refusal := contract.Errorf(contract.PathNotAllowed, "writing through a symlinked directory is not allowed").On(f.display(l))
	parts := strings.Split(filepath.ToSlash(l.rel), "/")
	dir := l.root
	defer func() {
		if dir != l.root {
			dir.Close()
		}
	}()
	for _, part := range parts[:len(parts)-1] {
		st, err := dir.Lstat(part)
		switch {
		case err == nil && st.Mode()&os.ModeSymlink != 0, contract.IsRootEscape(err):
			return refusal
		case err != nil, !st.IsDir():
			return nil
		}
		next, err := dir.OpenRoot(part)
		if err != nil {
			if contract.IsRootEscape(err) {
				return refusal
			}
			return nil
		}
		if dir != l.root {
			dir.Close()
		}
		dir = next
	}
	return nil
}

// insideGitDir reports whether a parent of l, up to the root, is a git directory.
func (f *server) insideGitDir(l loc) bool {
	for {
		parent := l.parent()
		if contract.LooksLikeGitDir(filepath.Join(parent.dir, parent.rel)) {
			return true
		}
		if l = parent; l.isRoot() {
			return false
		}
	}
}

// gitDirAt recognizes a git directory, bare or not, in a world, by what git itself needs.
func gitDirAt(w world, l loc) bool {
	names, err := w.readdir(l)
	if err != nil {
		return false
	}
	pieces := map[string]kind{}
	for _, name := range names {
		if p, ok := pieceOf(name); ok {
			if st, err := w.stat(l.child(name)); err == nil {
				pieces[p] = st.kind
			}
		}
	}
	return completes(pieces)
}

// guardTree also refuses a move, a copy or a delete of a directory that holds a .git entry, so
// that a whole repository is not moved, copied or deleted by a file tool.
func (r *runner) guardTree(p planned) *contract.Error {
	if p.c.Op != "move" && p.c.Op != "copy" && p.c.Op != "delete" {
		return nil
	}
	if r.holdsGit(p.at) {
		return gitRefusal(r.f.display(p.at))
	}
	if r.holdsSecret(p.at) {
		return contract.Errorf(contract.PathNotAllowed, "the folder holds a secret file of the project (secret_files in %s), so it is not moved, copied or deleted", ConfigFile).On(r.f.display(p.at))
	}
	return nil
}

func (r *runner) holdsGit(l loc) bool {
	if st, err := r.w.stat(l); err != nil || st.kind != kindDir {
		return false
	}
	names, err := r.w.readdir(l)
	if err != nil {
		return false
	}
	if gitDirAt(r.w, l) {
		return true
	}
	for _, name := range names {
		if contract.IsGitName(name) || r.holdsGit(l.child(name)) {
			return true
		}
	}
	return false
}

// gitPieces are the entries that make a directory look like a git directory to git itself.
var gitPieces = []string{"HEAD", "objects", "refs", "commondir"}

// pieceOf returns which piece a name is, comparing without case because a case-insensitive disk
// finds HEAD under head.
func pieceOf(name string) (string, bool) {
	for _, p := range gitPieces {
		if strings.EqualFold(name, p) {
			return p, true
		}
	}
	return "", false
}

// completes reports whether the pieces make a git directory, as is_git_directory of git does: a
// HEAD file and either a commondir file or both the directories objects and refs. A symlink
// counts for any piece, because git follows it. A commondir sends git to the objects and refs of
// another folder, so HEAD plus commondir is enough.
func completes(pieces map[string]kind) bool {
	isFile := func(k kind, ok bool) bool { return ok && (k == kindFile || k == kindSymlink) }
	isDir := func(k kind, ok bool) bool { return ok && (k == kindDir || k == kindSymlink) }
	head, hasHead := pieces["HEAD"]
	if !isFile(head, hasHead) {
		return false
	}
	common, hasCommon := pieces["commondir"]
	objects, hasObjects := pieces["objects"]
	refs, hasRefs := pieces["refs"]
	return isFile(common, hasCommon) || (isDir(objects, hasObjects) && isDir(refs, hasRefs))
}

// piecesOf lists the git pieces that dir holds in the world, with their kinds.
func (r *runner) piecesOf(dir loc) map[string]kind {
	out := map[string]kind{}
	names, err := r.w.readdir(dir)
	if err != nil {
		return out
	}
	for _, name := range names {
		if p, ok := pieceOf(name); ok {
			if st, err := r.w.stat(dir.child(name)); err == nil {
				out[p] = st.kind
			}
		}
	}
	return out
}

func lookalikeRefusal(target string) *contract.Error {
	return contract.Errorf(contract.PathNotAllowed,
		"this change would make a folder look like a git folder (HEAD with commondir, or HEAD with objects and refs); git would run the hooks and config in it, so it is refused; use git-mcp for repositories").On(target)
}

// guardLookalike refuses a change after which a directory in a root would hold HEAD, objects and
// refs, whatever the order of the changes that built it. Each step is checked on its own, so the
// piece that completes the set is the one that fails, in a single call and across calls.
func (r *runner) guardLookalike(p planned) *contract.Error {
	switch p.c.Op {
	case "write":
		return r.createdCompletes(p.at, kindFile)
	case "mkdir":
		return r.createdCompletes(p.at, kindDir)
	case "move", "copy":
		st, err := r.w.stat(p.at)
		if err != nil {
			return nil // the operation reports the missing source itself
		}
		if e := r.createdCompletes(p.to, st.kind); e != nil {
			return e
		}
		if st.kind == kindDir {
			return r.treeCompletes(p.at, p.to, p.c.Op == "copy")
		}
	}
	return nil
}

// createdCompletes checks the directory that gains an entry of kind k at target. The entries that
// a write or a mkdir creates above the target are chains of one child, which never complete a set,
// so only the deepest directory that exists matters.
func (r *runner) createdCompletes(target loc, k kind) *contract.Error {
	if target.isRoot() {
		return nil
	}
	name, parent := target.base(), target.parent()
	if _, exists, _ := r.statOf(target); !exists {
		for {
			if _, ok, _ := r.statOf(parent); ok || parent.isRoot() {
				break
			}
			name, k, parent = parent.base(), kindDir, parent.parent()
		}
	}
	piece, ok := pieceOf(name)
	if !ok {
		return nil
	}
	have := r.piecesOf(parent)
	have[piece] = k
	if completes(have) {
		return lookalikeRefusal(r.f.display(target))
	}
	return nil
}

// treeCompletes checks every directory of a tree that a move or a copy puts at to. A copy merges
// into a directory that exists, so its entries count with the entries of the tree.
func (r *runner) treeCompletes(from, to loc, merge bool) *contract.Error {
	names, err := r.w.readdir(from)
	if err != nil {
		return nil
	}
	have := map[string]kind{}
	if merge {
		have = r.piecesOf(to)
	}
	var dirs []string
	for _, name := range names {
		st, err := r.w.stat(from.child(name))
		if err != nil {
			continue
		}
		if p, ok := pieceOf(name); ok {
			have[p] = st.kind
		}
		if st.kind == kindDir {
			dirs = append(dirs, name)
		}
	}
	if completes(have) {
		return lookalikeRefusal(r.f.display(to))
	}
	for _, name := range dirs {
		sub := to.child(name)
		if e := r.treeCompletes(from.child(name), sub, merge && r.isDir(sub)); e != nil {
			return e
		}
	}
	return nil
}

func (r *runner) isDir(l loc) bool {
	st, err := r.w.stat(l)
	return err == nil && st.kind == kindDir
}

// guardRestoreLookalike is the same check for a restore, which puts back many entries at once.
// The entries count with what the disk holds in the same directory.
func (f *server) guardRestoreLookalike(items []restorable) *contract.Error {
	r := &runner{f: f, w: diskWorld{}}
	added := map[string]map[string]kind{}
	dirs := map[string]loc{}
	for _, it := range items {
		if !it.entry.Existed || it.at.isRoot() {
			continue
		}
		piece, ok := pieceOf(it.at.base())
		if !ok {
			continue
		}
		parent := it.at.parent()
		k := kindFile
		switch it.entry.Type {
		case "dir":
			k = kindDir
		case "symlink":
			k = kindSymlink
		}
		if added[parent.key()] == nil {
			added[parent.key()] = r.piecesOf(parent)
			dirs[parent.key()] = parent
		}
		added[parent.key()][piece] = k
	}
	for key, have := range added {
		if completes(have) {
			return lookalikeRefusal(f.display(dirs[key]))
		}
	}
	return nil
}
