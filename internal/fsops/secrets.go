package fsops

import (
	"context"
	"fmt"
	"io/fs"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/is-equal/nudge/internal/contract"
	"github.com/is-equal/nudge/internal/secretfiles"
)

// The tools never read, search, compare or change a secret file of the project's nudge.yaml
// (package secretfiles); a listing shows its name, marked protected. The list is read when the
// roots open, so a change of it takes effect when the agent tool restarts.

// ConfigFile is the project file, at the root, that holds the secret-file patterns.
const ConfigFile = secretfiles.ConfigFile

// secrets are the rules of one root.
type secrets struct {
	*secretfiles.Rules
	// real is the root with its symlinks resolved, to place the target of a symlink.
	real string
}

// loadSecrets reads the nudge.yaml of the root and, through git, the one of the main branch at the
// same place, so a checkout of an older commit keeps the protection.
func loadSecrets(root fs.FS, dir string, timeout time.Duration) *secrets {
	lists := []*secretfiles.Rules{secretfiles.Load(root)}
	if bin, err := exec.LookPath("git"); err == nil {
		for _, ref := range secretfiles.MainRefs {
			ctx, cancel := context.WithTimeout(context.Background(), timeout)
			raw, status := runGit(ctx, bin, dir, "cat-file", "blob", ref+":./"+secretfiles.ConfigFile)
			cancel()
			if status == gitOK {
				lists = append(lists, secretfiles.Parse(raw))
			}
		}
	}
	s := &secrets{Rules: secretfiles.Combine(lists...), real: dir}
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		s.real = real
	}
	return s
}

// secretPath reports whether the path of l is a secret file, without following symlinks.
func (f *server) secretPath(l loc) bool {
	if f.isOutside(l.dir) {
		return !l.approved && f.hidden(filepath.Join(l.dir, l.rel))
	}
	s := f.secrets[l.dir]
	return s != nil && !l.isRoot() && s.Match(l.fsPath())
}

// walkSecret returns the check of a walk from start. A walk follows no symlink below its start,
// so the start is resolved once: a file at start/x is the file at real/x, and both paths count.
func (f *server) walkSecret(start loc) func(loc) bool {
	if f.isOutside(start.dir) {
		return func(l loc) bool { return (l != start || !l.approved) && f.hidden(filepath.Join(l.dir, l.rel)) }
	}
	s := f.secrets[start.dir]
	if s == nil || s.None() {
		return func(loc) bool { return false }
	}
	real := start.fsPath()
	if r, err := filepath.EvalSymlinks(filepath.Join(start.dir, start.rel)); err == nil {
		if rel, err := filepath.Rel(s.real, r); err == nil && !strings.HasPrefix(rel, "..") {
			real = filepath.ToSlash(rel)
		}
	}
	prefix := start.fsPath()
	return func(l loc) bool {
		if f.secretPath(l) {
			return true
		}
		rest := strings.TrimPrefix(l.fsPath(), prefix)
		if prefix == "." {
			rest = "/" + l.fsPath()
		}
		return real != prefix && s.Match(strings.TrimPrefix(real+rest, "./"))
	}
}

// isSecret reports whether l, or the file that l leads to through symlinks, is a secret file.
func (f *server) isSecret(l loc) bool {
	if f.isOutside(l.dir) {
		return f.secretPath(l)
	}
	s := f.secrets[l.dir]
	if s == nil || l.isRoot() || s.None() {
		return false
	}
	if s.Match(l.fsPath()) {
		return true
	}
	real, err := filepath.EvalSymlinks(filepath.Join(l.dir, l.rel))
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(s.real, real)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return false
	}
	return s.Match(filepath.ToSlash(rel))
}

// secretRefusal is the answer to a tool that would read or change a secret file.
func (f *server) secretRefusal(l loc) *contract.Error {
	if f.isOutside(l.dir) {
		return contract.Errorf(contract.PathNotAllowed, "the path can hold credentials or the settings of an agent tool, or it is the server's backups or a project folder, so the tools reach it only by its own path and with the person's consent").On(f.display(l))
	}
	if s := f.secrets[l.dir]; s != nil && s.Err() != nil {
		return contract.Errorf(contract.PathNotAllowed, "%s cannot be used (%v), so every file counts as secret; fix it and restart the agent tool", ConfigFile, s.Err()).On(f.display(l))
	}
	return contract.Errorf(contract.PathNotAllowed, "the file is a secret file of the project (secret_files in %s), so the tools do not read, search, compare or change it", ConfigFile).On(f.display(l))
}

// guardSecret refuses l when it is a secret file.
func (f *server) guardSecret(l loc) *contract.Error {
	if f.isSecret(l) {
		return f.secretRefusal(l)
	}
	return nil
}

// holdsSecret reports whether the folder l holds a secret file at any depth, in the world.
func (r *runner) holdsSecret(l loc) bool {
	if st, err := r.w.stat(l); err != nil || st.kind != kindDir {
		return false
	}
	names, err := r.w.readdir(l)
	if err != nil {
		return false
	}
	for _, name := range names {
		c := l.child(name)
		if r.f.isSecret(c) || r.holdsSecret(c) {
			return true
		}
	}
	return false
}

func secretsLeftOut(n int, verb string) string {
	return fmt.Sprintf("%d secret files of %s were not %s", n, ConfigFile, verb)
}
