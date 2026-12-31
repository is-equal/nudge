package gitops

import (
	"context"
	"fmt"
	"strings"

	"github.com/is-equal/nudge/internal/contract"
)

type createBranchIn struct {
	target
	Name       string `json:"name" jsonschema:"new branch name"`
	StartPoint string `json:"start_point,omitempty" jsonschema:"commit, branch or tag to start from; default HEAD"`
	Switch     bool   `json:"switch,omitempty" jsonschema:"also switch to the new branch; default false"`
}

func (s *service) createBranch(ctx context.Context, _ *contract.Call, r *repo, in createBranchIn) contract.Result {
	if e := r.checkBranch(ctx, in.Name); e != nil {
		return contract.Fail("Invalid branch name", e)
	}
	start := firstNonEmpty(in.StartPoint, "HEAD")
	sha, err := r.commitOf(ctx, start)
	if err != nil {
		return contract.Fail("Invalid start point", err)
	}
	res := contract.Result{Resources: []string{r.display(), "refs/heads/" + in.Name}}
	if _, err := r.run(ctx, spec{args: []string{"branch", "--end-of-options", in.Name, sha}}); err != nil {
		res.Summary, res.Errors = "Could not create the branch", []*contract.Error{err}
		return res
	}
	if in.Switch {
		if _, err := r.run(ctx, spec{args: []string{"switch", "--end-of-options", in.Name}}); err != nil {
			res.Summary, res.Errors = "The branch was created but switching failed", []*contract.Error{err}
			return res
		}
	}
	res.Summary = fmt.Sprintf("Created branch %s at %s", in.Name, shortSHA(sha))
	res.Data = map[string]any{"name": in.Name, "sha": sha, "switched": in.Switch}
	return res
}

type switchBranchIn struct {
	target
	Name   string `json:"name" jsonschema:"branch to switch to, or with detach a commit, tag or branch to check out"`
	Detach bool   `json:"detach,omitempty" jsonschema:"check the revision out as a detached HEAD; default false"`
}

func (s *service) switchBranch(ctx context.Context, _ *contract.Call, r *repo, in switchBranchIn) contract.Result {
	args := []string{"switch"}
	if in.Detach {
		sha, err := r.commitOf(ctx, in.Name)
		if err != nil {
			return contract.Fail("Invalid revision", err)
		}
		args = append(args, "--detach", sha)
	} else {
		if e := r.checkBranch(ctx, in.Name); e != nil {
			return contract.Fail("Invalid branch name", e)
		}
		args = append(args, "--end-of-options", in.Name)
	}
	res := contract.Result{Resources: []string{r.display(), in.Name}}
	before := r.head(ctx)
	if _, err := r.run(ctx, spec{args: args}); err != nil {
		res.Summary, res.Errors = "Could not switch", []*contract.Error{err}
		return res
	}
	res.Summary = "Switched to " + in.Name
	res.Data = map[string]any{"branch": r.currentBranch(ctx), "head": r.head(ctx), "previous_head": before}
	return res
}

type renameBranchIn struct {
	target
	OldName string `json:"old_name" jsonschema:"current branch name"`
	NewName string `json:"new_name" jsonschema:"new branch name; it must not exist"`
}

func (s *service) renameBranch(ctx context.Context, _ *contract.Call, r *repo, in renameBranchIn) contract.Result {
	for _, name := range []string{in.OldName, in.NewName} {
		if e := r.checkBranch(ctx, name); e != nil {
			return contract.Fail("Invalid branch name", e)
		}
	}
	res := contract.Result{Resources: []string{r.display(), "refs/heads/" + in.OldName, "refs/heads/" + in.NewName}}
	if _, err := r.run(ctx, spec{args: []string{"branch", "-m", "--end-of-options", in.OldName, in.NewName}}); err != nil {
		res.Summary, res.Errors = "Could not rename the branch", []*contract.Error{err}
		return res
	}
	res.Summary = fmt.Sprintf("Renamed %s to %s", in.OldName, in.NewName)
	res.Data = map[string]any{"old_name": in.OldName, "new_name": in.NewName}
	return res
}

type deleteBranchIn struct {
	target
	Name  string   `json:"name,omitempty" jsonschema:"branch to delete; give name or names"`
	Names []string `json:"names,omitempty" jsonschema:"branches to delete in one call, 1 to 100; each has its own result, and one that fails does not stop the others"`
	Force bool     `json:"force,omitempty" jsonschema:"delete even if the branch is not merged; needs the server flag --allow-destructive"`
}

func (s *service) deleteBranches(ctx context.Context, _ *contract.Call, r *repo, in deleteBranchIn) contract.Result {
	names, many, e := oneOrMany(in.Name, in.Names, "name", "names")
	if e != nil {
		return contract.Fail("Invalid arguments", e)
	}
	if in.Force {
		if e := s.srv.RequireDestructive("deleting an unmerged branch"); e != nil {
			return contract.Fail("Deletion refused", e)
		}
	}
	return each(names, many, "name", "branches deleted", func(name string) contract.Result {
		return r.deleteBranch(ctx, deleteBranchIn{Name: name, Force: in.Force})
	})
}

func (r *repo) deleteBranch(ctx context.Context, in deleteBranchIn) contract.Result {
	if e := r.checkBranch(ctx, in.Name); e != nil {
		return contract.Fail("Invalid branch name", e)
	}
	if r.currentBranch(ctx) == in.Name {
		return contract.Fail("Deletion refused", contract.Errorf(contract.InvalidState, "%s is the current branch; switch to another branch first", in.Name))
	}
	tip, err := r.commitOf(ctx, "refs/heads/"+in.Name)
	if err != nil {
		return contract.Fail("Branch not found", contract.Errorf(contract.ResourceNotFound, "branch %q does not exist", in.Name).On(in.Name))
	}
	flag := map[bool]string{true: "-D", false: "-d"}[in.Force]
	res := contract.Result{Resources: []string{r.display(), "refs/heads/" + in.Name}}
	data := map[string]any{"name": in.Name, "tip": tip, "restore": fmt.Sprintf("git branch %s %s", in.Name, tip)}
	if _, err := r.run(ctx, spec{args: []string{"branch", flag, "--end-of-options", in.Name}}); err != nil {
		res.Summary, res.Errors = "Could not delete the branch", []*contract.Error{err}
		if !strings.Contains(err.Message, "not fully merged") {
			return res
		}
		// git calls a branch unmerged when its commits came to HEAD by cherry-pick or rebase, with
		// other shas. Their changes are in HEAD then, so the deletion loses no work.
		picked, missing := r.cherry(ctx, tip)
		if picked == 0 || len(missing) > 0 {
			message := fmt.Sprintf("branch %s is not fully merged; merge it, or delete with force if the server allows it", in.Name)
			if picked > 0 {
				message = fmt.Sprintf("branch %s is not fully merged: HEAD has the changes of %d of its commits, and not of %s; merge it, or delete with force if the server allows it",
					in.Name, picked, strings.Join(missing, ", "))
			}
			res.Errors = []*contract.Error{contract.Errorf(contract.InvalidState, "%s", message)}
			return res
		}
		if _, err := r.run(ctx, spec{args: []string{"branch", "-D", "--end-of-options", in.Name}}); err != nil {
			res.Errors = []*contract.Error{err}
			return res
		}
		res.Errors = nil
		data["merged_by"], data["equivalent_commits"] = "cherry_pick", picked
	}
	res.Summary = fmt.Sprintf("Deleted branch %s (was %s)", in.Name, shortSHA(tip))
	res.Data = data
	return res
}

// maxMissingCommits bounds the commits that a refused deletion names.
const maxMissingCommits = 10

// cherry compares the commits that tip has and HEAD lacks with the commits of HEAD, by their
// changes: picked counts the ones whose change HEAD has under another sha, and missing names the
// others as "short sha subject". git leaves merge commits out of this comparison.
func (r *repo) cherry(ctx context.Context, tip string) (picked int, missing []string) {
	out, err := r.try(ctx, spec{args: []string{"cherry", "-v", "--abbrev=7", "HEAD", tip}, readOnly: true})
	if err != nil || out.failed() {
		return 0, nil
	}
	for _, l := range nonEmptyLines(out.stdout) {
		switch mark, rest, _ := strings.Cut(l, " "); {
		case mark == "-":
			picked++
		case len(missing) < maxMissingCommits:
			missing = append(missing, clip(rest, 80))
		default:
			return picked, append(missing, "more")
		}
	}
	return picked, missing
}

func (s *service) registerBranchWriteTools() {
	addTool(s, contract.Tool{Name: "git_create_branch", Title: "Create branch", Effect: contract.Additive,
		Description: "Creates a branch at a start point (default HEAD) and optionally switches to it. Fails if the name exists."},
		s.createBranch)
	addTool(s, contract.Tool{Name: "git_switch_branch", Title: "Switch branch", Effect: contract.Additive,
		Description: "Switches to an existing branch, or with detach checks a revision out as a detached HEAD. It never discards changes: if local changes are in the way, " +
			"it fails with INVALID_STATE; commit or stash them first."},
		s.switchBranch)
	addTool(s, contract.Tool{Name: "git_rename_branch", Title: "Rename branch", Effect: contract.Additive,
		Description: "Renames a local branch. Fails if the new name exists. It does not change remotes."},
		s.renameBranch)
	addTool(s, contract.Tool{Name: "git_delete_branch", Title: "Delete branch", Effect: contract.Destructive,
		Description: "Deletes a local branch that is fully merged, or whose commits all came to HEAD by cherry-pick or rebase, so HEAD has their changes under other shas. " +
			"The current branch cannot be deleted. A refusal names the commits whose changes HEAD lacks. With force it also deletes an unmerged branch, which needs the server flag --allow-destructive. " +
			"Pass names to delete several branches in one call: the result then has one entry per branch, and one that fails does not stop the others. " +
			"Returns the tip sha and the command that restores the branch."},
		s.deleteBranches, contract.At("names", contract.Items(1, maxBatch)))
}
