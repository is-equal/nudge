package contract

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Roots are the directories a server may touch. They come only from the server's own
// configuration, never from a tool argument or from file content.
type Roots struct {
	list []root
	// extra are the system temp folders of filesystem-mcp: open by absolute path, never the base of
	// a relative path, and not part of the project for its backups or its secret files.
	extra []root
}

type root struct {
	given string // absolute and clean, as configured
	real  string // with symlinks resolved, for example /private/tmp for /tmp on macOS
}

// NewRoots checks that each path is an existing directory.
func NewRoots(paths []string) (*Roots, error) {
	if len(paths) == 0 {
		return nil, Errorf(InvalidArgument, "no root configured; start the server with --root DIR")
	}
	r := &Roots{}
	for _, p := range paths {
		abs, err := filepath.Abs(p)
		if err != nil {
			return nil, Errorf(InvalidPath, "root %q: %v", p, err)
		}
		real, err := filepath.EvalSymlinks(abs)
		if err != nil {
			return nil, Errorf(InvalidPath, "root %q does not exist", p)
		}
		info, err := os.Stat(real)
		if err != nil || !info.IsDir() {
			return nil, Errorf(InvalidPath, "root %q is not a directory", p)
		}
		r.list = append(r.list, root{given: filepath.Clean(abs), real: real})
	}
	return r, nil
}

// AddTemp opens the temp folders, by absolute path, besides the project roots. A folder that is
// missing, inside a root or another temp folder, or that holds a root or the state dir is left out:
// a walk of it would pass the secret files of the project or the server's backups.
func (r *Roots) AddTemp(dirs []string, stateDir string) {
	state := ""
	if stateDir != "" {
		state, _ = realOfNearestExisting(stateDir)
	}
	all := func() []root { return append(slices.Clone(r.list), r.extra...) }
	for _, d := range dirs {
		if d == "" || !filepath.IsAbs(d) {
			continue
		}
		real, err := filepath.EvalSymlinks(d)
		if err != nil {
			continue
		}
		if info, err := os.Stat(real); err != nil || !info.IsDir() {
			continue
		}
		if state != "" {
			if _, in := inside(real, state); in {
				continue
			}
		}
		if slices.ContainsFunc(all(), func(x root) bool {
			_, a := inside(x.real, real)
			_, b := inside(real, x.real)
			return a || b
		}) {
			continue
		}
		r.extra = append(r.extra, root{given: filepath.Clean(d), real: real})
	}
}

// All returns the real path of each root and then of each temp folder.
func (r *Roots) All() []string {
	dirs := r.Dirs()
	for _, x := range r.extra {
		dirs = append(dirs, x.real)
	}
	return dirs
}

// IsTemp reports whether dir, as All returns it, is a temp folder.
func (r *Roots) IsTemp(dir string) bool {
	return slices.ContainsFunc(r.extra, func(x root) bool { return x.real == dir })
}

// allowed names the places a path may be in, for a refusal.
func (r *Roots) allowed() string {
	s := "the allowed roots: " + strings.Join(r.Dirs(), ", ")
	if len(r.extra) > 0 {
		var t []string
		for _, x := range r.extra {
			t = append(t, x.real)
		}
		s += ", and the temp folders: " + strings.Join(t, ", ")
	}
	return s
}

// Dirs returns the real path of each root, in configuration order.
func (r *Roots) Dirs() []string {
	dirs := make([]string, len(r.list))
	for i, x := range r.list {
		dirs[i] = x.real
	}
	return dirs
}

// Resolve maps a tool argument to a root and a path relative to it. It is a lexical check: it
// rejects "..", NUL bytes and absolute paths outside every root. It does not follow symlinks;
// filesystem-mcp opens files through os.Root, and git-mcp calls ResolveExisting.
//
// An empty path means the root itself. A relative path needs exactly one root, because with
// several roots it is ambiguous; the agent then passes an absolute path.
func (r *Roots) Resolve(p string) (rootDir, rel string, err *Error) {
	if strings.ContainsRune(p, 0) {
		return "", "", Errorf(InvalidPath, "path contains a NUL byte")
	}
	if !filepath.IsAbs(p) {
		if len(r.list) != 1 {
			return "", "", Errorf(AmbiguousTarget, "several roots are configured; give an absolute path inside one of them: %s", strings.Join(r.Dirs(), ", ")).On(p)
		}
		rel, err := cleanRelative(p)
		if err != nil {
			return "", "", err.On(p)
		}
		return r.list[0].real, rel, nil
	}
	clean := filepath.Clean(p)
	for _, x := range append(slices.Clone(r.list), r.extra...) {
		for _, base := range []string{x.real, x.given} {
			if rel, ok := inside(base, clean); ok {
				return x.real, rel, nil
			}
		}
	}
	return "", "", Errorf(PathNotAllowed, "path is outside %s", r.allowed()).On(p)
}

// ResolveExisting resolves an existing path with its symlinks and checks that the real path is
// still inside its root. git-mcp uses it for repository and worktree directories, because git
// itself follows symlinks.
func (r *Roots) ResolveExisting(p string) (string, *Error) {
	rootDir, rel, e := r.Resolve(p)
	if e != nil {
		return "", e
	}
	real, err := filepath.EvalSymlinks(filepath.Join(rootDir, rel))
	if err != nil {
		return "", Errorf(ResourceNotFound, "path does not exist").On(p)
	}
	if _, ok := inside(rootDir, real); !ok {
		return "", Errorf(PathNotAllowed, "path resolves through a symlink to a place outside its root").On(p)
	}
	return real, nil
}

// Display gives the path to show to the agent: relative to its root when there is one root,
// absolute otherwise and in a temp folder, so the agent can pass it back unchanged.
func (r *Roots) Display(rootDir, rel string) string {
	if len(r.list) == 1 && rootDir == r.list[0].real {
		if rel == "" {
			return "."
		}
		return filepath.ToSlash(rel)
	}
	return filepath.Join(rootDir, rel)
}

// checkOutside fails when dir is inside a root or holds one, because the agent could then read
// and rewrite the server's own files, such as backups, with the normal tools. An empty dir means
// none is configured.
func (r *Roots) checkOutside(dir string) error {
	if dir == "" {
		return nil
	}
	real, err := realOfNearestExisting(dir)
	if err != nil {
		return Errorf(InvalidPath, "state dir %q: %v", dir, err)
	}
	for _, x := range r.list {
		if _, in := inside(x.real, real); in {
			return Errorf(InvalidArgument, "the state dir %s is inside the root %s; give --state-dir outside every root", dir, x.real)
		}
		if _, in := inside(real, x.real); in {
			return Errorf(InvalidArgument, "the root %s is inside the state dir %s; give --state-dir outside every root", x.real, dir)
		}
	}
	return nil
}

// realOfNearestExisting resolves symlinks in the longest existing prefix of p and appends the
// rest, because the state dir may not exist yet.
func realOfNearestExisting(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	missing := ""
	for dir := abs; ; dir = filepath.Dir(dir) {
		if real, err := filepath.EvalSymlinks(dir); err == nil {
			return filepath.Join(real, missing), nil
		}
		if filepath.Dir(dir) == dir {
			return abs, nil
		}
		missing = filepath.Join(filepath.Base(dir), missing)
	}
}

// IsRootEscape reports whether an os.Root call refused a path that leaves the root, through ".."
// or a symlink. Go does not export that error, so this matches its text in one place; the
// contract tests catch a change of that text in a new Go version.
func IsRootEscape(err error) bool {
	return err != nil && strings.Contains(err.Error(), "path escapes from parent")
}

// cleanRelative rejects a relative path that climbs out of its root.
func cleanRelative(p string) (string, *Error) {
	clean := filepath.Clean(p)
	if clean == "." {
		return "", nil
	}
	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", Errorf(PathNotAllowed, "path climbs out of the root with \"..\"")
	}
	return clean, nil
}

// inside reports whether target is base or below it, comparing whole path elements, so
// /root_evil is not inside /root.
func inside(base, target string) (string, bool) {
	rel, err := filepath.Rel(base, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	if rel == "." {
		rel = ""
	}
	return rel, true
}
