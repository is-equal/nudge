package gitops

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/is-equal/nudge/internal/contract"
)

// resolveNewPath resolves a path that may not exist yet. The closest existing parent is
// resolved through symlinks, so a symlink cannot lead the new directory out of its root.
func (s *service) resolveNewPath(arg string) (string, *contract.Error) {
	rootDir, rel, e := s.srv.Roots.Resolve(arg)
	if e != nil {
		return "", e
	}
	existing, rest := filepath.Join(rootDir, rel), ""
	for !exists(existing) {
		rest = filepath.Join(filepath.Base(existing), rest)
		existing = filepath.Dir(existing)
	}
	real, err := filepath.EvalSymlinks(existing)
	if err != nil {
		return "", contract.Errorf(contract.InvalidPath, "path cannot be resolved").On(arg)
	}
	full := filepath.Join(real, rest)
	if _, _, e := s.srv.Roots.Resolve(full); e != nil {
		return "", contract.Errorf(contract.PathNotAllowed, "path resolves outside the allowed roots").On(arg)
	}
	return full, nil
}

// refuseGitInternals keeps a worktree out of any git directory, not only this repository's. A
// checkout there could plant a hook that the next git command of that repository runs. The
// checks are on the names, including the Windows forms of .git, on every existing ancestor up to
// the root (a separate git dir or a bare repository looks like HEAD, objects and refs), and on
// this repository's own git dirs.
func (r *repo) refuseGitInternals(ctx context.Context, arg, full string) *contract.Error {
	denied := contract.Errorf(contract.PathNotAllowed, "a worktree cannot be inside a git directory").On(arg)
	rootDir, rel, e := r.s.srv.Roots.Resolve(full)
	if e != nil {
		return e
	}
	for _, part := range strings.FieldsFunc(arg+"/"+rel, func(c rune) bool { return c == '/' || c == filepath.Separator }) {
		if contract.IsGitName(part) {
			return denied
		}
	}
	for dir := full; ; dir = filepath.Dir(dir) {
		if contract.LooksLikeGitDir(dir) {
			return denied
		}
		if dir == rootDir || dir == filepath.Dir(dir) {
			break
		}
	}
	out, err := r.read(ctx, "rev-parse", "--path-format=absolute", "--git-dir", "--git-common-dir")
	if err != nil {
		return err
	}
	for _, dir := range nonEmptyLines(out.stdout) {
		real, evalErr := filepath.EvalSymlinks(dir)
		if evalErr != nil {
			real = dir
		}
		if rel, relErr := filepath.Rel(real, full); relErr == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return denied
		}
	}
	return nil
}

type addWorktreeIn struct {
	target
	Path       string `json:"path" jsonschema:"directory of the new worktree, inside a root; it must not exist yet"`
	Branch     string `json:"branch,omitempty" jsonschema:"existing branch to check out in the worktree"`
	NewBranch  string `json:"new_branch,omitempty" jsonschema:"create this branch for the worktree"`
	StartPoint string `json:"start_point,omitempty" jsonschema:"commit to start from; default HEAD"`
}

func (s *service) addWorktree(ctx context.Context, _ *contract.Call, r *repo, in addWorktreeIn) contract.Result {
	if in.Branch != "" && in.NewBranch != "" {
		return contract.Fail("Invalid arguments", contract.Errorf(contract.InvalidArgument, "give branch or new_branch, not both"))
	}
	path, e := s.resolveNewPath(in.Path)
	if e == nil {
		e = r.refuseGitInternals(ctx, in.Path, path)
	}
	if e != nil {
		return contract.Fail("Invalid path", e)
	}
	args := []string{"worktree", "add"}
	switch {
	case in.NewBranch != "":
		if e := r.checkBranch(ctx, in.NewBranch); e != nil {
			return contract.Fail("Invalid branch name", e)
		}
		args = append(args, "-b", in.NewBranch, path)
	case in.Branch != "":
		if e := r.checkBranch(ctx, in.Branch); e != nil {
			return contract.Fail("Invalid branch name", e)
		}
		args = append(args, path, in.Branch)
	default:
		args = append(args, "--detach", path)
	}
	if in.StartPoint != "" {
		if in.Branch != "" {
			return contract.Fail("Invalid arguments", contract.Errorf(contract.InvalidArgument, "start_point cannot be combined with an existing branch"))
		}
		sha, err := r.commitOf(ctx, in.StartPoint)
		if err != nil {
			return contract.Fail("Invalid start point", err)
		}
		args = append(args, sha)
	}
	res := contract.Result{Resources: []string{r.display(), s.display(path)}}
	if _, err := r.run(ctx, spec{args: args}); err != nil {
		res.Summary, res.Errors = "Could not add the worktree", []*contract.Error{err}
		return res
	}
	res.Summary = "Added the worktree at " + s.display(path)
	res.Data = map[string]any{"path": s.display(path), "branch": firstNonEmpty(in.NewBranch, in.Branch)}
	return res
}

// refuseIgnoredFiles stops a removal without force that would delete files git does not track,
// such as a .env, which the native command removes without asking.
func (r *repo) refuseIgnoredFiles(ctx context.Context, dir, shown string) *contract.Error {
	out, err := r.s.try(ctx, dir, spec{args: []string{"status", "--porcelain=v1", "--ignored", "-z"}, readOnly: true})
	if err != nil {
		return err
	}
	var files []string
	for _, rec := range splitNul(out.stdout) {
		if strings.HasPrefix(rec, "?? ") || strings.HasPrefix(rec, "!! ") {
			files = append(files, rec[3:])
		}
	}
	if len(files) == 0 {
		return nil
	}
	listed, _ := limitList(files, 20)
	return contract.Errorf(contract.InvalidState, "the worktree %s has %d ignored or untracked file(s) that removal would delete: %s. Remove with force, which needs the server flag --allow-destructive, once you know they can go",
		shown, len(files), strings.Join(listed, ", "))
}

type removeWorktreeIn struct {
	target
	Path  string   `json:"path,omitempty" jsonschema:"directory of the worktree to remove; give path or paths"`
	Paths []string `json:"paths,omitempty" jsonschema:"directories of the worktrees to remove in one call, 1 to 100; each has its own result"`
	Force bool     `json:"force,omitempty" jsonschema:"remove even with changes in it; needs the server flag --allow-destructive"`
}

func (s *service) removeWorktrees(ctx context.Context, _ *contract.Call, r *repo, in removeWorktreeIn) contract.Result {
	paths, many, e := oneOrMany(in.Path, in.Paths, "path", "paths")
	if e != nil {
		return contract.Fail("Invalid arguments", e)
	}
	if in.Force {
		if e := s.srv.RequireDestructive("removing a worktree with changes"); e != nil {
			return contract.Fail("Removal refused", e)
		}
	}
	return each(paths, many, "path", "worktrees removed", func(path string) contract.Result {
		return s.removeWorktree(ctx, r, removeWorktreeIn{Path: path, Force: in.Force})
	})
}

func (s *service) removeWorktree(ctx context.Context, r *repo, in removeWorktreeIn) contract.Result {
	abs, e := s.srv.Roots.ResolveExisting(in.Path)
	if e != nil {
		return contract.Fail("Invalid path", e)
	}
	list, e := r.worktrees(ctx)
	if e != nil {
		return contract.Fail("Could not list the worktrees", e)
	}
	index := -1
	for i, w := range list {
		if real, err := filepath.EvalSymlinks(w.abs); err == nil && real == abs {
			index = i
		}
	}
	if index < 0 {
		return contract.Fail("Not a worktree", contract.Errorf(contract.ResourceNotFound, "%s is not a worktree of this repository", in.Path).On(in.Path))
	}
	if index == 0 {
		return contract.Fail("Removal refused", contract.Errorf(contract.InvalidState, "%s is the main worktree and cannot be removed", in.Path))
	}
	args := []string{"worktree", "remove"}
	if in.Force {
		args = append(args, "--force")
	} else if e := r.refuseIgnoredFiles(ctx, list[index].abs, in.Path); e != nil {
		return contract.Fail("Removal refused", e)
	}
	res := contract.Result{Resources: []string{r.display(), s.display(abs)}}
	if _, err := r.run(ctx, spec{args: append(args, list[index].abs)}); err != nil {
		res.Summary, res.Errors = "Could not remove the worktree", []*contract.Error{err}
		return res
	}
	res.Summary = fmt.Sprintf("Removed the worktree %s", in.Path)
	res.Data = map[string]any{"path": in.Path, "branch": list[index].Branch}
	return res
}

func (s *service) registerWorktreeTools() {
	addTool(s, contract.Tool{Name: "git_add_worktree", Title: "Add worktree", Effect: contract.Additive,
		Description: "Creates a new worktree, a second checkout of the repository in its own directory, which must be inside an allowed root and must not exist. " +
			"Give new_branch to create a branch for it, branch to check out an existing one (it must not be checked out elsewhere), or neither for a detached checkout."},
		s.addWorktree)
	addTool(s, contract.Tool{Name: "git_remove_worktree", Title: "Remove worktree", Effect: contract.Destructive,
		Description: "Removes a linked worktree. Fails with INVALID_STATE if it has changes, unless force is set, which needs the server flag --allow-destructive. The main worktree cannot be removed. " +
			"Pass paths to remove several worktrees in one call, each with its own result."},
		s.removeWorktrees, contract.At("paths", contract.Items(1, maxBatch)))
}
