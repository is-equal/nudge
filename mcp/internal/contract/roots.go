package contract

import (
	"os"
	"path/filepath"
	"strings"
)

// Roots are the directories a server may touch. They come only from the server's own
// configuration, never from a tool argument or from file content.
type Roots struct {
	list []root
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
	for _, x := range r.list {
		for _, base := range []string{x.real, x.given} {
			if rel, ok := inside(base, clean); ok {
				return x.real, rel, nil
			}
		}
	}
	return "", "", Errorf(PathNotAllowed, "path is outside the allowed roots: %s", strings.Join(r.Dirs(), ", ")).On(p)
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
// absolute otherwise, so the agent can pass it back unchanged.
func (r *Roots) Display(rootDir, rel string) string {
	if len(r.list) == 1 {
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
