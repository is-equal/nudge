package gitops

import (
	"context"
	"fmt"
	"strings"

	"github.com/is-equal/nudge/internal/contract"
)

type saveStashIn struct {
	target
	Message          string   `json:"message,omitempty" jsonschema:"label for the stash"`
	IncludeUntracked bool     `json:"include_untracked,omitempty" jsonschema:"also stash untracked files; default false"`
	Paths            []string `json:"paths,omitempty" jsonschema:"stash only these paths, relative to the repository top level"`
}

func (s *service) saveStash(ctx context.Context, _ *contract.Call, r *repo, in saveStashIn) contract.Result {
	paths, e := r.repoPaths(in.Paths)
	if e != nil {
		return contract.Fail("Invalid path", e)
	}
	args := []string{"stash", "push"}
	if in.IncludeUntracked {
		args = append(args, "--include-untracked")
	}
	if in.Message != "" {
		args = append(args, "-m", in.Message)
	}
	res := contract.Result{Resources: append([]string{r.display(), "refs/stash"}, paths...)}
	out, err := r.run(ctx, spec{args: args, paths: paths})
	if err != nil {
		res.Summary, res.Errors = "Could not stash", []*contract.Error{err}
		return res
	}
	if strings.Contains(out.stdout, "No local changes to save") {
		return contract.Fail("Nothing to stash", contract.Errorf(contract.InvalidState, "there are no local changes to stash"))
	}
	sha, _ := r.stashSHA(ctx, "stash@{0}")
	res.Summary = "Saved the changes as stash@{0}"
	res.Data = map[string]any{"stash": "stash@{0}", "sha": sha}
	return res
}

func (r *repo) stashSHA(ctx context.Context, ref string) (string, *contract.Error) {
	out, err := r.try(ctx, spec{args: []string{"rev-parse", "--verify", "--quiet", ref}, readOnly: true})
	if err != nil {
		return "", err
	}
	if out.failed() {
		return "", contract.Errorf(contract.ResourceNotFound, "%s does not exist", ref).On(ref)
	}
	return strings.TrimSpace(out.stdout), nil
}

// stashMadeOn returns the branch a stash was made on, or "" when it is unknown or detached.
func (r *repo) stashMadeOn(ctx context.Context, ref string) string {
	out, err := r.try(ctx, spec{args: []string{"log", "-g", "-1", "--format=%gs", ref}, readOnly: true})
	if err != nil || out.failed() {
		return ""
	}
	return stashBranch(strings.TrimSpace(out.stdout))
}

// stashRefOf finds the stash with the given sha as stash@{n} now. Indexes move whenever any
// process pushes or drops a stash, so a drop must look the index up again.
func (r *repo) stashRefOf(ctx context.Context, sha string) (string, bool) {
	out, err := r.try(ctx, spec{args: []string{"stash", "list", "--format=%H"}, readOnly: true})
	if err != nil || out.failed() {
		return "", false
	}
	for i, l := range nonEmptyLines(out.stdout) {
		if l == sha {
			return fmt.Sprintf("stash@{%d}", i), true
		}
	}
	return "", false
}

type applyStashIn struct {
	target
	Stash string `json:"stash,omitempty" jsonschema:"stash to apply, such as stash@{1}; default stash@{0}"`
	Pop   bool   `json:"pop,omitempty" jsonschema:"also drop the stash after it applied cleanly; default false"`
}

func (s *service) applyStash(ctx context.Context, _ *contract.Call, r *repo, in applyStashIn) contract.Result {
	ref := firstNonEmpty(in.Stash, "stash@{0}")
	if e := checkStash(ref); e != nil {
		return contract.Fail("Invalid stash", e)
	}
	sha, e := r.stashSHA(ctx, ref)
	if e != nil {
		return contract.Fail("Stash not found", e)
	}
	made, current := r.stashMadeOn(ctx, ref), r.currentBranch(ctx)
	verb := map[bool]string{true: "pop", false: "apply"}[in.Pop]
	res := contract.Result{Resources: []string{r.display(), ref}}
	// Apply by sha and drop by the sha's current index, so a stash pushed meanwhile is not the
	// one that gets dropped.
	out, err := r.try(ctx, spec{args: []string{"stash", "apply", sha}})
	if err != nil {
		res.Summary, res.Errors = "Could not apply the stash", []*contract.Error{err}
		return res
	}
	if out.failed() {
		res = r.operationFailed(ctx, res, "Stash "+verb, out)
		res.Warnings = []string{"the stash was kept, so nothing is lost"}
		return res
	}
	res.Summary = fmt.Sprintf("Applied %s", ref)
	if in.Pop {
		if now, found := r.stashRefOf(ctx, sha); !found {
			res.Warnings = append(res.Warnings, "the stash is gone already, so nothing was dropped")
		} else if _, err := r.run(ctx, spec{args: []string{"stash", "drop", now}}); err != nil {
			res.Warnings = append(res.Warnings, "the stash was applied but could not be dropped: "+err.Message)
		}
	}
	if made != "" && made != current {
		res.Warnings = append(res.Warnings, fmt.Sprintf("%s was made on branch %q and the current branch is %q; the stash stack is shared by every worktree, so check that this is the stash you meant", ref, made, firstNonEmpty(current, "(detached)")))
	}
	res.Data = map[string]any{"stash": ref, "sha": sha, "dropped": in.Pop}
	return res
}

type dropStashIn struct {
	target
	Stash string `json:"stash" jsonschema:"stash to delete, such as stash@{0}"`
}

func (s *service) dropStash(ctx context.Context, _ *contract.Call, r *repo, in dropStashIn) contract.Result {
	if e := checkStash(in.Stash); e != nil {
		return contract.Fail("Invalid stash", e)
	}
	sha, e := r.stashSHA(ctx, in.Stash)
	if e != nil {
		return contract.Fail("Stash not found", e)
	}
	res := contract.Result{Resources: []string{r.display(), in.Stash}}
	now, found := r.stashRefOf(ctx, sha)
	if !found {
		return contract.Fail("Stash not found", contract.Errorf(contract.ConcurrentModification, "%s is gone already; list the stashes again", in.Stash).On(in.Stash))
	}
	if _, err := r.run(ctx, spec{args: []string{"stash", "drop", now}}); err != nil {
		res.Summary, res.Errors = "Could not drop the stash", []*contract.Error{err}
		return res
	}
	res.Summary = fmt.Sprintf("Dropped %s (%s)", in.Stash, shortSHA(sha))
	res.Data = map[string]any{"stash": in.Stash, "sha": sha, "restore": "git stash store " + sha}
	return res
}

type createTagIn struct {
	target
	Name    string `json:"name" jsonschema:"tag name"`
	Target  string `json:"target,omitempty" jsonschema:"commit to tag; default HEAD"`
	Message string `json:"message,omitempty" jsonschema:"makes an annotated tag with this message; omit for a lightweight tag"`
}

func (s *service) createTag(ctx context.Context, _ *contract.Call, r *repo, in createTagIn) contract.Result {
	if e := r.checkTag(ctx, in.Name); e != nil {
		return contract.Fail("Invalid tag name", e)
	}
	sha, err := r.commitOf(ctx, firstNonEmpty(in.Target, "HEAD"))
	if err != nil {
		return contract.Fail("Invalid target", err)
	}
	if in.Message == "" && r.tagSigningEnabled(ctx) {
		return contract.Fail("Message needed", contract.Errorf(contract.InvalidArgument, "tag signing is on; give a message"))
	}
	args := []string{"tag"}
	if in.Message != "" {
		args = append(args, "-a", "-m", in.Message)
	}
	args = append(args, "--end-of-options", in.Name, sha)
	res := contract.Result{Resources: []string{r.display(), "refs/tags/" + in.Name}}
	if _, err := r.run(ctx, spec{args: args}); err != nil {
		res.Summary, res.Errors = "Could not create the tag", []*contract.Error{err}
		return res
	}
	res.Summary = fmt.Sprintf("Created tag %s at %s", in.Name, shortSHA(sha))
	res.Data = map[string]any{"name": in.Name, "sha": sha, "annotated": in.Message != ""}
	return res
}

func (r *repo) tagSigningEnabled(ctx context.Context) bool {
	out, err := r.try(ctx, spec{args: []string{"config", "--type=bool", "--get", "tag.gpgsign"}, readOnly: true})
	return err == nil && strings.TrimSpace(out.stdout) == "true"
}

type deleteTagIn struct {
	target
	Name string `json:"name" jsonschema:"tag to delete locally"`
}

func (s *service) deleteTag(ctx context.Context, _ *contract.Call, r *repo, in deleteTagIn) contract.Result {
	if e := r.checkTag(ctx, in.Name); e != nil {
		return contract.Fail("Invalid tag name", e)
	}
	out, err := r.try(ctx, spec{args: []string{"rev-parse", "--verify", "--quiet", "refs/tags/" + in.Name}, readOnly: true})
	if err != nil || out.failed() {
		return contract.Fail("Tag not found", contract.Errorf(contract.ResourceNotFound, "tag %q does not exist", in.Name).On(in.Name))
	}
	sha := strings.TrimSpace(out.stdout)
	res := contract.Result{Resources: []string{r.display(), "refs/tags/" + in.Name}}
	if _, err := r.run(ctx, spec{args: []string{"tag", "-d", "--end-of-options", in.Name}}); err != nil {
		res.Summary, res.Errors = "Could not delete the tag", []*contract.Error{err}
		return res
	}
	res.Summary = fmt.Sprintf("Deleted tag %s (it was %s); remote tags are not touched", in.Name, shortSHA(sha))
	res.Data = map[string]any{"name": in.Name, "sha": sha, "restore": fmt.Sprintf("git tag %s %s", in.Name, sha)}
	return res
}

func (s *service) registerStashTagTools() {
	addTool(s, contract.Tool{Name: "git_save_stash", Title: "Save stash", Effect: contract.Additive,
		Description: "Saves local changes to the stash and restores a clean working tree. Optionally limits it to some paths and includes untracked files. " +
			"It is also the safe way to discard the changes of some paths: they leave the working tree and stay in the stash until git_drop_stash. Fails with INVALID_STATE when there is nothing to stash."},
		s.saveStash, contract.At("paths", contract.Items(1, 100)), contract.At("message", contract.Length(1, 1000)))
	addTool(s, contract.Tool{Name: "git_apply_stash", Title: "Apply stash", Effect: contract.Additive,
		Description: "Applies a stash to the working tree, and with pop drops it afterwards. Conflicts give GIT_CONFLICT and the stash is kept. " +
			"The stash stack is shared by every worktree, so a warning says when the stash was made on another branch than the current one."},
		s.applyStash)
	addTool(s, contract.Tool{Name: "git_drop_stash", Title: "Drop stash", Effect: contract.Destructive,
		Description: "Deletes one stash entry. Returns its sha and the command that stores it back."},
		s.dropStash)
	addTool(s, contract.Tool{Name: "git_create_tag", Title: "Create tag", Effect: contract.Additive,
		Description: "Creates a tag on a commit (default HEAD). With a message the tag is annotated, and the person's tag.gpgSign setting applies. Fails if the tag exists."},
		s.createTag, contract.At("message", contract.Length(1, 20000)))
	addTool(s, contract.Tool{Name: "git_delete_tag", Title: "Delete tag", Effect: contract.Destructive,
		Description: "Deletes a local tag; remote tags are not touched. Returns the sha it pointed to."},
		s.deleteTag)
}
