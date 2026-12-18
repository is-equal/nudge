package gitops

import (
	"context"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/is-equal/nudge/mcp/internal/contract"
)

var (
	revisionPattern = regexp.MustCompile(`^[A-Za-z0-9._/@{}^~+-]{1,200}$`)
	remotePattern   = regexp.MustCompile(`^[A-Za-z0-9._][A-Za-z0-9._-]*$`)
	stashPattern    = regexp.MustCompile(`^stash@\{\d{1,6}\}$`)
	shaPattern      = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)
	refPattern      = regexp.MustCompile(`^[A-Za-z0-9._/*?-]{1,100}$`)
)

// checkRevision accepts a conservative set of characters and never a leading dash, so a revision
// cannot be read as an option. Spaces, colons and quotes are out, which also rules out
// "rev:path" and ":/text" forms.
func checkRevision(rev string) *contract.Error {
	if strings.HasPrefix(rev, "-") || !revisionPattern.MatchString(rev) {
		return contract.Errorf(contract.InvalidArgument, "%q is not a valid revision; use a branch, a tag, a sha, or forms such as HEAD~2 and HEAD@{1}", clip(rev, 60)).On(clip(rev, 60))
	}
	return nil
}

func checkRemote(name string) *contract.Error {
	if !remotePattern.MatchString(name) {
		return contract.Errorf(contract.InvalidArgument, "%q is not a valid remote name", clip(name, 60))
	}
	return nil
}

func checkStash(ref string) *contract.Error {
	if !stashPattern.MatchString(ref) {
		return contract.Errorf(contract.InvalidArgument, "%q is not a stash reference; use stash@{N}", clip(ref, 60))
	}
	return nil
}

func checkPattern(p string) *contract.Error {
	if strings.HasPrefix(p, "-") || !refPattern.MatchString(p) {
		return contract.Errorf(contract.InvalidArgument, "%q is not a valid pattern; use letters, digits, ./_- and the wildcards * and ?", clip(p, 60))
	}
	return nil
}

func checkToken(token string) (head, other string, e *contract.Error) {
	parts := strings.Split(token, ":")
	if len(parts) != 2 || !shaPattern.MatchString(parts[0]) || !shaPattern.MatchString(parts[1]) {
		return "", "", contract.Errorf(contract.InvalidArgument, "state_token is not valid; take it from the matching preview tool")
	}
	return parts[0], parts[1], nil
}

// checkBranch validates a branch name with git itself, then rejects what git expands, such as
// @{-1}, and anything that starts with a dash.
func (r *repo) checkBranch(ctx context.Context, name string) *contract.Error {
	bad := contract.Errorf(contract.InvalidArgument, "%q is not a valid branch name", clip(name, 60)).On(clip(name, 60))
	if name == "" || len(name) > 255 || strings.HasPrefix(name, "-") || strings.Contains(name, "@{") || strings.ContainsRune(name, 0) {
		return bad
	}
	out, err := r.try(ctx, spec{args: []string{"check-ref-format", "--branch", name}, readOnly: true})
	if err != nil {
		return err
	}
	if out.failed() || strings.TrimSpace(out.stdout) != name {
		return bad
	}
	return nil
}

func (r *repo) checkTag(ctx context.Context, name string) *contract.Error {
	bad := contract.Errorf(contract.InvalidArgument, "%q is not a valid tag name", clip(name, 60)).On(clip(name, 60))
	if name == "" || len(name) > 255 || strings.HasPrefix(name, "-") || strings.ContainsRune(name, 0) {
		return bad
	}
	out, err := r.try(ctx, spec{args: []string{"check-ref-format", "refs/tags/" + name}, readOnly: true})
	if err != nil {
		return err
	}
	if out.failed() {
		return bad
	}
	return nil
}

func (r *repo) checkRemoteExists(ctx context.Context, name string) *contract.Error {
	if e := checkRemote(name); e != nil {
		return e
	}
	names, err := r.remotes(ctx)
	if err != nil {
		return err
	}
	for _, n := range names {
		if n == name {
			return nil
		}
	}
	return contract.Errorf(contract.ResourceNotFound, "remote %q does not exist", name).On(name)
}

// repoPath turns a path argument into a clean path relative to the top level of the repository.
func (r *repo) repoPath(p string) (string, *contract.Error) {
	if p == "" || strings.ContainsRune(p, 0) {
		return "", contract.Errorf(contract.InvalidPath, "a path is empty or contains a NUL byte")
	}
	if filepath.IsAbs(p) {
		rel, err := filepath.Rel(r.top, filepath.Clean(p))
		if err != nil {
			return "", contract.Errorf(contract.PathNotAllowed, "path is outside the repository").On(clip(p, 80))
		}
		p = rel
	}
	clean := filepath.Clean(p)
	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", contract.Errorf(contract.PathNotAllowed, "path climbs out of the repository").On(clip(p, 80))
	}
	return filepath.ToSlash(clean), nil
}

func (r *repo) repoPaths(paths []string) ([]string, *contract.Error) {
	clean := make([]string, 0, len(paths))
	for _, p := range paths {
		c, e := r.repoPath(p)
		if e != nil {
			return nil, e
		}
		clean = append(clean, c)
	}
	return clean, nil
}
