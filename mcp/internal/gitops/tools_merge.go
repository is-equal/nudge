package gitops

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/is-equal/nudge/mcp/internal/contract"
)

type mergeTreeResult struct {
	tree      string
	conflicts []string
}

// mergeTree computes a merge without touching the working tree or the index.
func (r *repo) mergeTree(ctx context.Context, a, b string) (mergeTreeResult, *contract.Error) {
	out, err := r.try(ctx, spec{args: []string{"merge-tree", "--write-tree", "--name-only", "--messages", a, b}, readOnly: true})
	if err != nil {
		return mergeTreeResult{}, err
	}
	if out.code > 1 {
		return mergeTreeResult{}, r.fail(ctx, out)
	}
	lines := strings.Split(out.stdout, "\n")
	res := mergeTreeResult{tree: strings.TrimSpace(lines[0])}
	if out.code == 1 {
		for _, l := range lines[1:] {
			if l == "" {
				break
			}
			res.conflicts = append(res.conflicts, l)
		}
	}
	return res, nil
}

// scratchObjects makes a temporary object directory for one command sequence. The returned
// environment makes git write new objects there and read the repository's own as an alternate.
func (r *repo) scratchObjects(ctx context.Context, stateDir string) ([]string, func(), *contract.Error) {
	out, err := r.read(ctx, "rev-parse", "--path-format=absolute", "--git-path", "objects")
	if err != nil {
		return nil, nil, err
	}
	objects := strings.TrimSpace(out.stdout)
	if !filepath.IsAbs(objects) {
		objects = filepath.Join(r.top, objects)
	}
	// Git splits this variable at ':' (';' on Windows) unless a path is double-quoted.
	objects = `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(objects) + `"`
	if stateDir != "" {
		_ = os.MkdirAll(stateDir, 0o700)
	}
	tmp, mkErr := os.MkdirTemp(stateDir, "preview-objects-")
	if mkErr != nil {
		return nil, nil, contract.Errorf(contract.GitCommandFailed, "could not make a temporary object directory: %s", mkErr)
	}
	env := []string{"GIT_OBJECT_DIRECTORY=" + tmp, "GIT_ALTERNATE_OBJECT_DIRECTORIES=" + objects}
	return env, func() { _ = os.RemoveAll(tmp) }, nil
}

func (r *repo) isAncestor(ctx context.Context, ancestor, descendant string) bool {
	out, err := r.try(ctx, spec{args: []string{"merge-base", "--is-ancestor", ancestor, descendant}, readOnly: true})
	return err == nil && out.code == 0
}

// commitsBetween lists at most limit commits of exclude..include, newest first, or oldest first
// among the newest limit with reverse. total is exact.
func (r *repo) commitsBetween(ctx context.Context, exclude, include string, limit int, reverse bool) (commits []commitSummary, total int, err *contract.Error) {
	out, err := r.read(ctx, "log", fmt.Sprintf("-n%d", limit), "--format="+commitFormat, "--end-of-options", exclude+".."+include)
	if err != nil {
		return nil, 0, err
	}
	commits = parseCommits(out.stdout)
	if reverse {
		for i, j := 0, len(commits)-1; i < j; i, j = i+1, j-1 {
			commits[i], commits[j] = commits[j], commits[i]
		}
	}
	return commits, r.countCommits(ctx, include, "--not", exclude), nil
}

// listLimit picks how many items a preview lists: what the agent asked, or a default that fits
// the response budget.
func (s *service) listLimit(requested, max, itemBytes int) int {
	if requested > 0 {
		return requested
	}
	fit := s.srv.Cfg.MaxResponseBytes / 3 / itemBytes
	if fit < 3 {
		fit = 3
	}
	if fit > max {
		fit = max
	}
	return fit
}

// boundedChanges lists at most limit changed files. The totals come from --shortstat, so they stay
// exact when git prints more than the output cap and the list is cut.
func (r *repo) boundedChanges(ctx context.Context, diffCmd []string, limit int) (files []fileChange, total totals, truncated bool, err *contract.Error) {
	build := func(extra ...string) []string {
		return append(append([]string{diffCmd[0]}, extra...), diffCmd[1:]...)
	}
	short, err := r.read(ctx, build("--shortstat")...)
	if err != nil {
		return nil, totals{}, false, err
	}
	total = parseShortstat(short.stdout)
	status, err := r.run(ctx, spec{args: build("-M", "--name-status", "-z"), readOnly: true, cutOK: true})
	if err != nil {
		return nil, total, false, err
	}
	files = parseNameStatus(status.stdout)
	if status.truncated && len(files) > 0 {
		files = files[:len(files)-1]
	}
	numstat, err := r.run(ctx, spec{args: build("-M", "--numstat", "-z"), readOnly: true, cutOK: true})
	if err != nil {
		return nil, total, false, err
	}
	files = mergeCounts(files, parseNumstat(numstat.stdout))
	files, cut := limitList(files, limit)
	return files, total, cut || status.truncated || total.Files > len(files), nil
}

func parseShortstat(raw string) totals {
	var t totals
	for _, part := range strings.Split(raw, ",") {
		fields := strings.Fields(part)
		if len(fields) < 2 {
			continue
		}
		switch {
		case strings.HasPrefix(fields[1], "file"):
			t.Files = atoi(fields[0])
		case strings.HasPrefix(fields[1], "insertion"):
			t.Additions = atoi(fields[0])
		case strings.HasPrefix(fields[1], "deletion"):
			t.Deletions = atoi(fields[0])
		}
	}
	return t
}

// capList cuts a list and tells whether it did.
func capList(items []string, max int) ([]string, bool) {
	items, cut := limitList(items, max)
	return orEmpty(items), cut
}

type previewMergeIn struct {
	target
	Source string `json:"source" jsonschema:"branch, tag or commit to merge into the current branch"`
	Limit  int    `json:"limit,omitempty" jsonschema:"most commits and files to list; totals are always exact; default fits the response size"`
}

func (s *service) previewMerge(ctx context.Context, _ *contract.Call, r *repo, in previewMergeIn) contract.Result {
	head := r.head(ctx)
	if head == "" {
		return contract.Fail("Nothing to merge into", contract.Errorf(contract.InvalidState, "the current branch has no commits"))
	}
	source, err := r.commitOf(ctx, in.Source)
	if err != nil {
		return contract.Fail("Invalid source", err)
	}
	data := map[string]any{"source": in.Source, "source_sha": source, "head_sha": head, "state_token": head + ":" + source}
	if r.isAncestor(ctx, source, head) {
		data["up_to_date"], data["can_fast_forward"], data["conflicts"], data["files"], data["commits"] = true, false, []string{}, []fileChange{}, []commitSummary{}
		return contract.OK("Already up to date; there is nothing to merge", data)
	}
	data["up_to_date"] = false
	fastForward := r.isAncestor(ctx, head, source)
	data["can_fast_forward"] = fastForward
	tree, conflicts := source, []string{}
	if !fastForward {
		// merge-tree writes the merged trees as objects. They go to a temporary object directory
		// that reads the repository's objects, so a preview changes nothing, even under --profile read.
		scratch, cleanup, e := r.scratchObjects(ctx, s.srv.Cfg.StateDir)
		if e != nil {
			return contract.Fail("Could not preview the merge", e)
		}
		defer cleanup()
		scoped := *r
		scoped.env = scratch
		r = &scoped
		mt, err := r.mergeTree(ctx, head, source)
		if err != nil {
			return contract.Fail("Could not preview the merge", err)
		}
		tree, conflicts = mt.tree, orEmpty(mt.conflicts)
	}
	limit := s.listLimit(in.Limit, 50, 400)
	files, total, filesCut, err := r.boundedChanges(ctx, []string{"diff", head, tree}, limit)
	if err != nil {
		return contract.Fail("Could not preview the merge", err)
	}
	commits, commitTotal, err := r.commitsBetween(ctx, head, source, limit, false)
	if err != nil {
		return contract.Fail("Could not preview the merge", err)
	}
	data["conflicts"], data["conflicts_truncated"] = capList(conflicts, 200)
	data["files"], data["files_total"], data["files_truncated"], data["totals"] = orEmpty(files), total.Files, filesCut, total
	data["commits"], data["commits_total"], data["commits_truncated"] = orEmpty(commits), commitTotal, commitTotal > len(commits)
	summary := fmt.Sprintf("Merge of %s would change %d file(s), conflict in %d", in.Source, total.Files, len(conflicts))
	return contract.OK(summary, data)
}

type executeMergeIn struct {
	target
	Source     string `json:"source" jsonschema:"the same source as in the preview"`
	StateToken string `json:"state_token" jsonschema:"the state_token that git_preview_merge returned; the merge runs only if HEAD and the source are unchanged"`
	Strategy   string `json:"strategy,omitempty" jsonschema:"default (git decides), ff_only (fail unless a fast-forward) or no_ff (always create a merge commit)"`
	Message    string `json:"message,omitempty" jsonschema:"message of the merge commit"`
}

func (s *service) executeMerge(ctx context.Context, _ *contract.Call, r *repo, in executeMergeIn) contract.Result {
	tokenHead, tokenSource, e := checkToken(in.StateToken)
	if e != nil {
		return contract.Fail("Invalid state token", e)
	}
	source, err := r.commitOf(ctx, in.Source)
	if err != nil {
		return contract.Fail("Invalid source", err)
	}
	before := r.head(ctx)
	if before != tokenHead || source != tokenSource {
		return contract.Fail("State changed", contract.Errorf(contract.ConcurrentModification, "HEAD or the source moved since the preview; run git_preview_merge again"))
	}
	if e := r.requireNoOperation(ctx); e != nil {
		return contract.Fail("Operation in progress", e)
	}
	args := []string{"merge", "--no-edit"}
	switch in.Strategy {
	case "ff_only":
		args = append(args, "--ff-only")
	case "no_ff":
		args = append(args, "--no-ff")
	}
	if in.Message != "" {
		args = append(args, "-m", in.Message)
	}
	args = append(args, "--end-of-options", source)
	res := contract.Result{Resources: []string{r.display(), "HEAD", in.Source}}
	out, err := r.try(ctx, spec{args: args})
	if err != nil {
		res.Summary, res.Errors = "Merge failed", []*contract.Error{err}
		return res
	}
	if out.failed() {
		return r.operationFailed(ctx, res, "Merge", out)
	}
	after := r.head(ctx)
	res.Summary = fmt.Sprintf("Merged %s; HEAD is %s", in.Source, shortSHA(after))
	res.Data = map[string]any{"before": before, "after": after, "fast_forward": after == source, "conflicts": []string{}}
	res.Warnings = hookWarnings(out)
	return res
}

// operationFailed builds the result of a merge, rebase or pick that did not finish. A conflict
// leaves the operation in progress and the data says what to do next.
func (r *repo) operationFailed(ctx context.Context, res contract.Result, name string, out output) contract.Result {
	e := r.opFailure(ctx, out)
	res.Errors = []*contract.Error{e}
	res.Summary = name + " failed"
	res.Data = map[string]any{"in_progress": r.inProgress(ctx), "conflicts": orEmpty(r.unmerged(ctx))}
	if e.Code == contract.GitConflict {
		res.Summary = name + " stopped on conflicts; resolve them, then continue or abort"
	}
	return res
}

type previewRebaseIn struct {
	target
	Onto  string `json:"onto" jsonschema:"branch or commit to rebase the current branch onto"`
	Limit int    `json:"limit,omitempty" jsonschema:"most commits to list, the newest ones; the total is always exact; default fits the response size"`
}

func (s *service) previewRebase(ctx context.Context, _ *contract.Call, r *repo, in previewRebaseIn) contract.Result {
	head := r.head(ctx)
	if head == "" {
		return contract.Fail("Nothing to rebase", contract.Errorf(contract.InvalidState, "the current branch has no commits"))
	}
	onto, err := r.commitOf(ctx, in.Onto)
	if err != nil {
		return contract.Fail("Invalid target", err)
	}
	data := map[string]any{"onto": in.Onto, "onto_sha": onto, "head_sha": head, "state_token": head + ":" + onto, "branch": r.currentBranch(ctx)}
	commits, total, err := r.commitsBetween(ctx, onto, head, s.listLimit(in.Limit, 200, 400), true)
	if err != nil {
		return contract.Fail("Could not preview the rebase", err)
	}
	published := r.rangePublished(ctx, onto, head)
	data["commits_to_replay"], data["commits_total"], data["commits_truncated"], data["published"] = orEmpty(commits), total, total > len(commits), published
	data["up_to_date"] = r.isAncestor(ctx, onto, head)
	data["can_fast_forward"] = !data["up_to_date"].(bool) && r.isAncestor(ctx, head, onto)
	data["predicted_conflicts"], data["prediction"] = []string{}, "approximate: computed as one merge, while a rebase replays commit by commit"
	var warnings []string
	if published {
		warnings = append(warnings, "some of these commits are on a remote-tracking branch; rebasing them rewrites published history and needs the server flag --allow-destructive")
	}
	if !data["up_to_date"].(bool) && !data["can_fast_forward"].(bool) {
		mt, err := r.mergeTree(ctx, head, onto)
		if err != nil {
			return contract.Fail("Could not preview the rebase", err)
		}
		data["predicted_conflicts"], data["predicted_conflicts_truncated"] = capList(mt.conflicts, 200)
	}
	if r.countCommits(ctx, head, "--not", onto, "--merges") > 0 {
		warnings = append(warnings, "the range has merge commits; a rebase drops them and replays their changes as plain commits")
	}
	return contract.Result{Summary: fmt.Sprintf("Rebasing would replay %d commit(s)", total), Data: data, Warnings: warnings}
}

type executeRebaseIn struct {
	target
	Onto       string `json:"onto" jsonschema:"the same target as in the preview"`
	StateToken string `json:"state_token" jsonschema:"the state_token that git_preview_rebase returned"`
}

func (s *service) executeRebase(ctx context.Context, _ *contract.Call, r *repo, in executeRebaseIn) contract.Result {
	tokenHead, tokenOnto, e := checkToken(in.StateToken)
	if e != nil {
		return contract.Fail("Invalid state token", e)
	}
	onto, err := r.commitOf(ctx, in.Onto)
	if err != nil {
		return contract.Fail("Invalid target", err)
	}
	before := r.head(ctx)
	if before != tokenHead || onto != tokenOnto {
		return contract.Fail("State changed", contract.Errorf(contract.ConcurrentModification, "HEAD or the target moved since the preview; run git_preview_rebase again"))
	}
	if e := r.requireNoOperation(ctx); e != nil {
		return contract.Fail("Operation in progress", e)
	}
	if r.rangePublished(ctx, onto, before) {
		if e := s.srv.RequireDestructive("rebasing published commits"); e != nil {
			return contract.Fail("Rebase refused", e)
		}
	}
	res := contract.Result{Resources: []string{r.display(), "HEAD", in.Onto}}
	out, err := r.try(ctx, spec{args: []string{"rebase", "--end-of-options", onto}})
	if err != nil {
		res.Summary, res.Errors = "Rebase failed", []*contract.Error{err}
		return res
	}
	if out.failed() {
		return r.operationFailed(ctx, res, "Rebase", out)
	}
	after := r.head(ctx)
	res.Summary = fmt.Sprintf("Rebased onto %s; HEAD is %s, it was %s", in.Onto, shortSHA(after), shortSHA(before))
	res.Data = map[string]any{"before": before, "after": after, "conflicts": []string{}}
	res.Warnings = hookWarnings(out)
	return res
}

type pickIn struct {
	target
	Commits      []string `json:"commits" jsonschema:"commits to apply, in order, 1 to 50"`
	ExpectedHead string   `json:"expected_head,omitempty" jsonschema:"sha that HEAD must still have"`
}

func (s *service) pickOrRevert(verb string) func(context.Context, *contract.Call, *repo, pickIn) contract.Result {
	return func(ctx context.Context, _ *contract.Call, r *repo, in pickIn) contract.Result {
		if e := r.requireHead(ctx, in.ExpectedHead); e != nil {
			return contract.Fail("HEAD moved", e)
		}
		if e := r.requireNoOperation(ctx); e != nil {
			return contract.Fail("Operation in progress", e)
		}
		args := []string{verb}
		if verb == "revert" {
			args = append(args, "--no-edit")
		}
		args = append(args, "--end-of-options")
		for _, c := range in.Commits {
			sha, err := r.commitOf(ctx, c)
			if err != nil {
				return contract.Fail("Invalid commit", err)
			}
			args = append(args, sha)
		}
		before := r.head(ctx)
		res := contract.Result{Resources: append([]string{r.display(), "HEAD"}, in.Commits...)}
		out, err := r.try(ctx, spec{args: args})
		if err != nil {
			res.Summary, res.Errors = verb+" failed", []*contract.Error{err}
			return res
		}
		if out.failed() {
			return r.operationFailed(ctx, res, strings.ReplaceAll(verb, "-", " "), out)
		}
		after := r.head(ctx)
		res.Summary = fmt.Sprintf("Applied %d commit(s) with %s; HEAD is %s", len(in.Commits), verb, shortSHA(after))
		res.Data = map[string]any{"before": before, "after": after, "conflicts": []string{}}
		res.Warnings = hookWarnings(out)
		return res
	}
}

func (s *service) registerMergeTools() {
	token := contract.Pattern(`^[0-9a-f]{40,64}:[0-9a-f]{40,64}$`)
	sha := contract.Pattern(`^[0-9a-f]{40}([0-9a-f]{24})?$`)
	addTool(s, contract.Tool{Name: "git_preview_merge", Title: "Preview merge", Idempotent: true,
		Description: "Predicts what merging a source into the current branch would do, without changing the working tree or the index: whether it is already merged, whether it is a fast-forward, " +
			"the files that would conflict, the files that would change and the commits that would come in. Returns a state_token to pass to git_execute_merge."},
		s.previewMerge)
	addTool(s, contract.Tool{Name: "git_execute_merge", Title: "Execute merge", Effect: contract.Additive,
		Description: "Merges the source into the current branch. Needs the state_token of git_preview_merge, and fails with CONCURRENT_MODIFICATION if HEAD or the source changed since. " +
			"On conflicts it returns GIT_CONFLICT and leaves the merge in progress: use git_get_conflicts, git_resolve_conflicts and git_continue_operation, or git_abort_operation. " +
			"Signing and hooks run as in the person's terminal."},
		s.executeMerge, contract.At("strategy", contract.Enum("default", "ff_only", "no_ff")), contract.At("state_token", token), contract.At("message", contract.Length(1, 20000)))
	addTool(s, contract.Tool{Name: "git_preview_rebase", Title: "Preview rebase", Idempotent: true,
		Description: "Predicts what rebasing the current branch onto another would do, without changing anything: the commits that would be replayed, whether any of them is already on a remote-tracking branch (published), " +
			"and the files that may conflict. The conflict prediction is approximate. Returns a state_token to pass to git_execute_rebase."},
		s.previewRebase)
	addTool(s, contract.Tool{Name: "git_execute_rebase", Title: "Execute rebase", Effect: contract.Destructive,
		Description: "Rebases the current branch onto the target, non-interactively. Needs the state_token of git_preview_rebase. Rebasing published commits rewrites history and needs the server flag --allow-destructive. " +
			"On conflicts it returns GIT_CONFLICT and leaves the rebase in progress. Note that during a rebase, ours is the branch being rebased onto and theirs is your own commit."},
		s.executeRebase, contract.At("state_token", token))
	addTool(s, contract.Tool{Name: "git_cherry_pick", Title: "Cherry-pick", Effect: contract.Additive,
		Description: "Applies 1 to 50 commits, in order, on top of the current branch as new commits. A merge commit cannot be picked. On conflicts it returns GIT_CONFLICT and leaves the operation in progress."},
		s.pickOrRevert("cherry-pick"), contract.At("commits", contract.Items(1, 50)), contract.At("expected_head", sha))
	addTool(s, contract.Tool{Name: "git_revert", Title: "Revert commits", Effect: contract.Additive,
		Description: "Creates new commits that undo 1 to 50 commits, with the default message. History is not rewritten. On conflicts it returns GIT_CONFLICT and leaves the operation in progress."},
		s.pickOrRevert("revert"), contract.At("commits", contract.Items(1, 50)), contract.At("expected_head", sha))
}
