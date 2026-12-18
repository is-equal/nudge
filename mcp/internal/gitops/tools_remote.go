package gitops

import (
	"context"
	"fmt"
	"strings"

	"github.com/is-equal/nudge/mcp/internal/contract"
)

// upstreamRemote returns the remote that the branch tracks, if any.
func (r *repo) upstreamRemote(ctx context.Context, branch string) string {
	if branch == "" {
		return ""
	}
	out, err := r.try(ctx, spec{args: []string{"config", "--get", "branch." + branch + ".remote"}, readOnly: true})
	if err != nil || out.failed() {
		return ""
	}
	if name := strings.TrimSpace(out.stdout); name != "." {
		return name
	}
	return ""
}

// onlyRemote returns the single remote, or the error that tells the agent to choose.
func (r *repo) onlyRemote(ctx context.Context) (string, *contract.Error) {
	names, err := r.remotes(ctx)
	if err != nil {
		return "", err
	}
	switch len(names) {
	case 0:
		return "", contract.Errorf(contract.InvalidState, "the repository has no remote; add one with git remote add in a terminal")
	case 1:
		return names[0], nil
	}
	return "", contract.Errorf(contract.AmbiguousTarget, "several remotes exist (%s); pass remote", strings.Join(names, ", "))
}

type fetchIn struct {
	target
	Remote string `json:"remote,omitempty" jsonschema:"remote to fetch; optional when the repository has one remote"`
	All    bool   `json:"all,omitempty" jsonschema:"fetch every remote"`
	Prune  bool   `json:"prune,omitempty" jsonschema:"delete remote-tracking branches that no longer exist on the remote; default false"`
	Tags   bool   `json:"tags,omitempty" jsonschema:"also fetch all tags; default false"`
}

type fetchedRef struct {
	Status string `json:"status"`
	Ref    string `json:"ref"`
	Old    string `json:"old"`
	New    string `json:"new"`
}

var fetchFlags = map[string]string{" ": "fast_forward", "+": "forced_update", "-": "pruned", "t": "tag_updated", "*": "new", "!": "rejected", "=": "up_to_date"}

func parseFetch(raw string) (updated []fetchedRef, upToDate int) {
	for _, l := range strings.Split(raw, "\n") {
		if len(l) < 4 {
			continue
		}
		status, ok := fetchFlags[l[:1]]
		f := strings.Fields(l[1:])
		if !ok || len(f) != 3 {
			continue
		}
		if status == "up_to_date" {
			upToDate++
			continue
		}
		updated = append(updated, fetchedRef{Status: status, Old: f[0], New: f[1], Ref: f[2]})
	}
	return updated, upToDate
}

func (s *service) fetch(ctx context.Context, _ *contract.Call, r *repo, in fetchIn) contract.Result {
	args := []string{"fetch", "--porcelain"}
	for _, f := range []struct {
		on   bool
		flag string
	}{{in.Prune, "--prune"}, {in.Tags, "--tags"}} {
		if f.on {
			args = append(args, f.flag)
		}
	}
	remote := "all remotes"
	switch {
	case in.All:
		args = append(args, "--all")
	case in.Remote != "":
		if e := r.checkRemoteExists(ctx, in.Remote); e != nil {
			return contract.Fail("Invalid remote", e)
		}
		args, remote = append(args, "--end-of-options", in.Remote), in.Remote
	default:
		name, e := r.onlyRemote(ctx)
		if e != nil {
			return contract.Fail("Remote not chosen", e)
		}
		args, remote = append(args, "--end-of-options", name), name
	}
	res := contract.Result{Resources: []string{r.display(), remote}}
	out, err := r.run(ctx, spec{args: args})
	if err != nil {
		res.Summary, res.Errors = "Fetch failed", []*contract.Error{err}
		return res
	}
	updated, upToDate := parseFetch(out.stdout)
	res.Summary = fmt.Sprintf("Fetched %s: %d ref(s) updated", remote, len(updated))
	res.Data = map[string]any{"remote": remote, "updated": orEmpty(updated), "up_to_date": upToDate}
	return res
}

type pullIn struct {
	target
	Remote string `json:"remote,omitempty" jsonschema:"remote to pull from; default is the upstream of the current branch"`
	Branch string `json:"branch,omitempty" jsonschema:"remote branch to pull; needs remote"`
}

const divergedHelp = "the local and the remote branch diverged and the git configuration does not say how to combine them; " +
	"call git_fetch, then git_preview_merge and git_execute_merge, or git_preview_rebase and git_execute_rebase"

func (s *service) pull(ctx context.Context, _ *contract.Call, r *repo, in pullIn) contract.Result {
	args := []string{"pull"}
	if in.Branch != "" && in.Remote == "" {
		return contract.Fail("Invalid arguments", contract.Errorf(contract.InvalidArgument, "branch needs remote"))
	}
	if in.Remote != "" {
		if e := r.checkRemoteExists(ctx, in.Remote); e != nil {
			return contract.Fail("Invalid remote", e)
		}
		args = append(args, in.Remote)
	}
	if in.Branch != "" {
		if e := r.checkBranch(ctx, in.Branch); e != nil {
			return contract.Fail("Invalid branch", e)
		}
		args = append(args, in.Branch)
	}
	before := r.head(ctx)
	res := contract.Result{Resources: []string{r.display(), in.Remote, "HEAD"}}
	out, err := r.try(ctx, spec{args: args})
	if err != nil {
		res.Summary, res.Errors = "Pull failed", []*contract.Error{err}
		return res
	}
	if out.failed() {
		res.Summary, res.Errors = "Pull failed", []*contract.Error{r.pullFailure(ctx, out)}
		return res
	}
	after := r.head(ctx)
	res.Summary = "Pulled; HEAD is " + shortSHA(after)
	res.Data = map[string]any{"before": before, "after": after, "changed": before != after, "output": clip(redact(strings.TrimSpace(out.stdout)), 1000)}
	return res
}

func (r *repo) pullFailure(ctx context.Context, out output) *contract.Error {
	if strings.Contains(out.stderr, "reconcile divergent branches") || strings.Contains(out.stderr, "Not possible to fast-forward") {
		return contract.Errorf(contract.InvalidState, "%s", divergedHelp)
	}
	return r.opFailure(ctx, out)
}

type pushIn struct {
	target
	Remote         string `json:"remote,omitempty" jsonschema:"remote to push to; default is the upstream remote or the only remote"`
	Branch         string `json:"branch,omitempty" jsonschema:"local branch to push to the branch of the same name; default is the current branch"`
	SetUpstream    bool   `json:"set_upstream,omitempty" jsonschema:"make the remote branch the upstream of the local branch; default false"`
	ForceWithLease bool   `json:"force_with_lease,omitempty" jsonschema:"overwrite the remote branch only if it is still where this clone last saw it; needs the server flag --allow-destructive"`
}

type pushedRef struct {
	Status  string `json:"status"`
	Ref     string `json:"ref"`
	Summary string `json:"summary"`
}

var pushFlags = map[string]string{" ": "pushed", "+": "forced", "-": "deleted", "*": "new", "=": "up_to_date", "!": "rejected"}

func parsePush(raw string) []pushedRef {
	var refs []pushedRef
	for _, l := range strings.Split(raw, "\n") {
		parts := strings.SplitN(l, "\t", 3)
		if len(parts) != 3 || len(parts[0]) != 1 {
			continue
		}
		if status, ok := pushFlags[parts[0]]; ok {
			refs = append(refs, pushedRef{Status: status, Ref: parts[1], Summary: redact(parts[2])})
		}
	}
	return refs
}

func (s *service) push(ctx context.Context, _ *contract.Call, r *repo, in pushIn) contract.Result {
	if in.ForceWithLease {
		if e := s.srv.RequireDestructive("force push"); e != nil {
			return contract.Fail("Push refused", e)
		}
	}
	branch := in.Branch
	if branch == "" {
		if branch = r.currentBranch(ctx); branch == "" {
			return contract.Fail("Nothing to push", contract.Errorf(contract.InvalidState, "HEAD is detached; pass branch"))
		}
	}
	if e := r.checkBranch(ctx, branch); e != nil {
		return contract.Fail("Invalid branch", e)
	}
	remote, e := r.pushRemote(ctx, in.Remote, branch)
	if e != nil {
		return contract.Fail("Remote not chosen", e)
	}
	args := []string{"push", "--porcelain"}
	if in.SetUpstream {
		args = append(args, "--set-upstream")
	}
	if in.ForceWithLease {
		args = append(args, "--force-with-lease")
	}
	refspec := "refs/heads/" + branch + ":refs/heads/" + branch
	args = append(args, "--end-of-options", remote, refspec)
	res := contract.Result{Resources: []string{r.display(), remote, "refs/heads/" + branch}}
	out, err := r.try(ctx, spec{args: args})
	if err != nil {
		res.Summary, res.Errors = "Push failed", []*contract.Error{err}
		return res
	}
	refs := parsePush(out.stdout)
	if out.failed() {
		res.Summary, res.Errors = "Push failed", []*contract.Error{r.fail(ctx, out)}
		res.Data = map[string]any{"remote": remote, "refs": orEmpty(refs)}
		return res
	}
	res.Summary = fmt.Sprintf("Pushed %s to %s", branch, remote)
	res.Data = map[string]any{"remote": remote, "branch": branch, "refs": orEmpty(refs)}
	return res
}

func (r *repo) pushRemote(ctx context.Context, given, branch string) (string, *contract.Error) {
	if given != "" {
		return given, r.checkRemoteExists(ctx, given)
	}
	if name := r.upstreamRemote(ctx, branch); name != "" {
		return name, r.checkRemoteExists(ctx, name)
	}
	return r.onlyRemote(ctx)
}

func (s *service) registerRemoteTools() {
	addTool(s, contract.Tool{Name: "git_fetch", Title: "Fetch", Effect: contract.Additive, Idempotent: true, Network: true,
		Description: "Downloads new commits and refs from a remote without changing the working tree or local branches. remote is optional when there is one remote; " +
			"with several remotes pass remote or all. Reports the refs that changed. If the remote refuses the credentials the error is REMOTE_AUTHENTICATION_FAILED and retryable after the person approves a prompt."},
		s.fetch)
	addTool(s, contract.Tool{Name: "git_pull", Title: "Pull", Effect: contract.Additive, Network: true,
		Description: "Fetches and integrates the upstream of the current branch, as the person's pull.rebase and pull.ff settings say. " +
			"If the branches diverged and no setting tells how to combine them, it fails with INVALID_STATE and you should use git_fetch with the merge or rebase previews. " +
			"Conflicts give GIT_CONFLICT and leave the operation in progress."},
		s.pull)
	addTool(s, contract.Tool{Name: "git_push", Title: "Push", Effect: contract.Destructive, Network: true,
		Description: "Pushes a local branch to the branch of the same name on a remote. Defaults: the current branch and the upstream remote or the only remote. " +
			"A push that the remote rejects because it has newer commits fails with INVALID_STATE: fetch and integrate first. " +
			"force_with_lease overwrites remote history and needs the server flag --allow-destructive; plain force is not available."},
		s.push)
}
