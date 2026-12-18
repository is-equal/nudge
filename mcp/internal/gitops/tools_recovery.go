package gitops

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/is-equal/nudge/mcp/internal/contract"
)

type previewRecoveryIn struct {
	target
	Limit int `json:"limit,omitempty" jsonschema:"most candidates; default 20"`
}

type recoveryCandidate struct {
	SHA      string         `json:"sha"`
	Short    string         `json:"short"`
	Date     string         `json:"date"`
	Subject  string         `json:"subject"`
	Source   string         `json:"source"`
	Selector string         `json:"selector,omitempty"`
	Action   string         `json:"reflog_action,omitempty"`
	Safe     map[string]any `json:"suggested_safe_action"`
	Risky    map[string]any `json:"risky_action"`
}

func (r *repo) candidate(ctx context.Context, sha, source, selector, action string) *recoveryCandidate {
	out, err := r.try(ctx, spec{args: []string{"log", "-1", "--format=%cI%x00%s", sha}, readOnly: true})
	if err != nil || out.failed() {
		return nil
	}
	date, subject, _ := strings.Cut(strings.TrimRight(out.stdout, "\n"), "\x00")
	short := shortCommit(sha)
	target := firstNonEmpty(selector, sha)
	return &recoveryCandidate{SHA: sha, Short: short, Date: date, Subject: subject, Source: source, Selector: selector, Action: action,
		Safe:  map[string]any{"action": "create_branch", "target": target, "branch_name": "recovery/" + short, "note": "adds a branch and changes nothing else"},
		Risky: map[string]any{"action": "reset_branch", "target": target, "note": "moves the current branch to this commit; needs the server flag --allow-destructive"}}
}

func (s *service) previewRecovery(ctx context.Context, _ *contract.Call, r *repo, in previewRecoveryIn) contract.Result {
	limit := atLeast(in.Limit, 20)
	head := r.head(ctx)
	seen := map[string]bool{head: true}
	var list []recoveryCandidate
	add := func(c *recoveryCandidate) {
		if c != nil && !seen[c.SHA] && len(list) < limit {
			seen[c.SHA] = true
			list = append(list, *c)
		}
	}
	refs := []string{"HEAD"}
	if branch := r.currentBranch(ctx); branch != "" {
		refs = append(refs, "refs/heads/"+branch)
	}
	for _, ref := range refs {
		entries, err := r.reflog(ctx, ref, limit*2)
		if err != nil {
			return contract.Fail("Could not read the reflog", err)
		}
		for _, e := range entries {
			add(r.candidate(ctx, e.SHA, "reflog:"+ref, e.Selector, e.Action))
		}
	}
	dangling, complete := r.danglingCommits(ctx, limit)
	for _, sha := range dangling {
		add(r.candidate(ctx, sha, "dangling", "", ""))
	}
	data := map[string]any{"dangling_search_complete": complete, "current_head": head, "candidates": orEmpty(list), "state_token": r.recoveryToken(ctx, head)}
	return contract.OK(fmt.Sprintf("%d recovery candidate(s)", len(list)), data)
}

// danglingTimeout bounds the search for dangling commits, which walks every object.
const danglingTimeout = 15 * time.Second

// danglingCommits lists commits that no ref and no reflog entry reaches. The search skips the
// content check of blobs (--connectivity-only) and stops after danglingTimeout; complete is false
// then, and the reflog candidates still stand.
func (r *repo) danglingCommits(ctx context.Context, limit int) (shas []string, complete bool) {
	ctx, cancel := context.WithTimeout(ctx, danglingTimeout)
	defer cancel()
	out, err := r.try(ctx, spec{args: []string{"fsck", "--dangling", "--connectivity-only", "--no-progress"}, readOnly: true})
	if err != nil || out.failed() || out.truncated {
		return nil, false
	}
	for _, l := range nonEmptyLines(out.stdout) {
		if sha, ok := strings.CutPrefix(l, "dangling commit "); ok && len(shas) < limit {
			shas = append(shas, strings.TrimSpace(sha))
		}
	}
	return shas, true
}

// recoveryToken covers HEAD and the branch it is on, because that is what a recovery moves.
func (r *repo) recoveryToken(ctx context.Context, head string) string {
	return firstNonEmpty(head, "none") + ":" + firstNonEmpty(r.currentBranch(ctx), "detached")
}

type executeRecoveryIn struct {
	target
	Target     string `json:"target" jsonschema:"the full 40-character sha of a candidate from git_preview_recovery"`
	Action     string `json:"action" jsonschema:"create_branch adds a branch at the target; reset_branch moves the current branch to it and needs the server flag --allow-destructive"`
	BranchName string `json:"branch_name,omitempty" jsonschema:"name of the new branch; required for create_branch"`
	StateToken string `json:"state_token" jsonschema:"the state_token that git_preview_recovery returned"`
}

func (s *service) executeRecovery(ctx context.Context, _ *contract.Call, r *repo, in executeRecoveryIn) contract.Result {
	head := r.head(ctx)
	if in.StateToken != r.recoveryToken(ctx, head) {
		return contract.Fail("State changed", contract.Errorf(contract.ConcurrentModification, "HEAD or the current branch changed since the preview; run git_preview_recovery again"))
	}
	sha, err := r.commitOf(ctx, in.Target)
	if err != nil {
		return contract.Fail("Target not found", err)
	}
	res := contract.Result{Resources: []string{r.display(), in.Target}}
	switch in.Action {
	case "create_branch":
		return r.recoverToBranch(ctx, res, in.BranchName, sha)
	default:
		return s.recoverByReset(ctx, res, r, sha, head)
	}
}

func (r *repo) recoverToBranch(ctx context.Context, res contract.Result, name, sha string) contract.Result {
	if name == "" {
		return contract.Fail("Branch name missing", contract.Errorf(contract.InvalidArgument, "create_branch needs branch_name"))
	}
	if e := r.checkBranch(ctx, name); e != nil {
		return contract.Fail("Invalid branch name", e)
	}
	res.Resources = append(res.Resources, "refs/heads/"+name)
	if _, err := r.run(ctx, spec{args: []string{"branch", "--end-of-options", name, sha}}); err != nil {
		res.Summary, res.Errors = "Could not create the branch", []*contract.Error{err}
		return res
	}
	res.Summary = fmt.Sprintf("Created branch %s at %s", name, shortSHA(sha))
	res.Data = map[string]any{"branch": name, "sha": sha}
	return res
}

func (s *service) recoverByReset(ctx context.Context, res contract.Result, r *repo, sha, previous string) contract.Result {
	if e := s.srv.RequireDestructive("moving the current branch"); e != nil {
		return contract.Fail("Reset refused", e)
	}
	if r.currentBranch(ctx) == "" {
		return contract.Fail("No branch to move", contract.Errorf(contract.InvalidState, "HEAD is detached; use create_branch"))
	}
	if _, err := r.run(ctx, spec{args: []string{"reset", "--keep", sha}}); err != nil {
		res.Summary, res.Errors = "Could not move the branch", []*contract.Error{err}
		return res
	}
	res.Summary = fmt.Sprintf("Moved the current branch to %s; it was %s", shortSHA(sha), shortSHA(previous))
	res.Data = map[string]any{"sha": sha, "previous_head": previous, "undo": "run git_preview_recovery again and reset_branch to " + previous}
	return res
}

func (s *service) registerRecoveryTools() {
	addTool(s, contract.Tool{Name: "git_preview_recovery", Title: "Preview recovery", Idempotent: true,
		Description: "Finds commits that you may want back after a reset, a rebase, an amend or a branch deletion: entries of the HEAD and current-branch reflogs, and dangling commits that nothing points to. " +
			"Each has sha, date, subject, source, a safe action (create_branch) and a risky one (reset_branch). Returns a state_token for git_execute_recovery."},
		s.previewRecovery, contract.At("limit", contract.Range(1, 100)))
	addTool(s, contract.Tool{Name: "git_execute_recovery", Title: "Execute recovery", Effect: contract.Destructive,
		Description: "Recovers a commit. create_branch adds a branch at the target and changes nothing else. reset_branch moves the current branch to the target with git reset --keep, " +
			"which keeps local changes and refuses if they conflict; it needs the server flag --allow-destructive. Returns the previous HEAD so that the move can be undone."},
		s.executeRecovery, contract.At("action", contract.Enum("create_branch", "reset_branch")), contract.At("target", contract.Pattern(`^[0-9a-f]{40}([0-9a-f]{24})?$`)))
}
