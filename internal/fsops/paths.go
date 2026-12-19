package fsops

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/is-equal/nudge/internal/contract"
)

// loc is a path inside one root. rel is never empty: it is "." for the root itself.
type loc struct {
	root *os.Root
	dir  string
	rel  string
	// approved is true for a path outside the project that can hold credentials or agent
	// settings, when the person allowed this very path; a child or a parent is not approved.
	approved bool
}

// locate resolves a tool argument for the call ac. A path outside every root goes to outside,
// which asks the person; at, when given, is the folder that a backup recorded for the path.
func (f *server) locate(ac *access, p string, at ...string) (loc, *contract.Error) {
	dir, rel, err := f.s.Roots.Resolve(p)
	if err != nil {
		// Only a path outside every root gets there: a secret file or .git is refused with the
		// same code elsewhere, and other tools must not be pointed at them.
		if err.Code == contract.PathNotAllowed {
			return f.outside(ac, p, strings.Join(at, ""), err)
		}
		return loc{}, err
	}
	if rel == "" {
		rel = "."
	}
	return loc{root: f.roots[dir], dir: dir, rel: rel}, nil
}

// outsideHint sends the agent to its own file tools for a file outside the project, as the server
// instructions say.
const outsideHint = "; for a file outside the project, such as your memory, plans or scratch files, use your agent tool's own file tools"

func (f *server) display(l loc) string {
	rel := l.rel
	if rel == "." {
		rel = ""
	}
	return f.s.Roots.Display(l.dir, rel)
}

func (l loc) key() string        { return l.dir + "\x00" + l.rel }
func (l loc) fsPath() string     { return filepath.ToSlash(l.rel) }
func (l loc) isRoot() bool       { return l.rel == "." }
func (l loc) child(n string) loc { return loc{root: l.root, dir: l.dir, rel: filepath.Join(l.rel, n)} }
func (l loc) parent() loc        { return loc{root: l.root, dir: l.dir, rel: filepath.Dir(l.rel)} }
func (l loc) base() string       { return filepath.Base(l.rel) }

// within reports whether l is other or lies below it.
func (l loc) within(other loc) bool {
	if l.dir != other.dir {
		return false
	}
	if other.isRoot() {
		return true
	}
	return l.rel == other.rel || strings.HasPrefix(l.rel, other.rel+string(filepath.Separator))
}

// fsError maps an error of the file system to a stable code.
func fsError(err error, target string) *contract.Error {
	var e *contract.Error
	switch {
	case errors.As(err, &e):
		return e
	case contract.IsRootEscape(err):
		return contract.Errorf(contract.PathNotAllowed, "the path leads outside its root, for example through a symlink").On(target)
	case errors.Is(err, errHashBudget):
		return limited("the files to hash are too large for one call", fmt.Sprintf("%d times the file limit of bytes hashed per call", maxHashFactor), "--max-file-bytes", "hash or compare fewer or smaller files in each call").On(target)
	case errors.Is(err, errNotRegular):
		return contract.Errorf(contract.UnsupportedContent, "the path is not a regular file (for example a pipe or a device), so it is not read").On(target)
	case errors.Is(err, fs.ErrNotExist):
		return contract.Errorf(contract.ResourceNotFound, "the path does not exist").On(target)
	case errors.Is(err, fs.ErrExist):
		return contract.Errorf(contract.ResourceAlreadyExists, "the path already exists").On(target)
	case errors.Is(err, syscall.ENOTDIR):
		return contract.Errorf(contract.InvalidState, "a part of the path is a file, not a directory").On(target)
	case errors.Is(err, fs.ErrPermission):
		return contract.Errorf(contract.PermissionDenied, "the operating system denied access to the path").On(target)
	}
	var pe *fs.PathError
	if errors.As(err, &pe) {
		err = pe.Err
	}
	return contract.Errorf(contract.InternalError, "the file system refused the operation: %v", err).On(target)
}

// withIndex puts the position of an item in a batch in front of an error message.
func withIndex(e *contract.Error, i int) *contract.Error {
	c := *e
	c.Message = "change " + strconv.Itoa(i) + ": " + e.Message
	return &c
}

// isMissing is true when the path does not exist, or when a part of it is a file, so that nothing
// can exist below it. Neither is an error of the root.
func isMissing(err error) bool {
	return (errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)) && !contract.IsRootEscape(err)
}
