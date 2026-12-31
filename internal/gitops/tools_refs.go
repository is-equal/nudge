package gitops

import (
	"context"
	"fmt"
	"strings"

	"github.com/is-equal/nudge/internal/contract"
)

type repoOnly struct{ target }

type listBranchesIn struct {
	target
	Scope   string `json:"scope,omitempty" jsonschema:"local (default), remote or all"`
	Pattern string `json:"pattern,omitempty" jsonschema:"only names that match, such as feature/*"`
	Limit   int    `json:"limit,omitempty" jsonschema:"most branches; default 100"`
	Base    string `json:"base,omitempty" jsonschema:"count ahead and behind against this branch or revision, such as main, and not against each upstream"`
}

// branchInfo has ahead and behind against ComparedWith: the upstream of the branch, or the base
// of the call. They are null when there is nothing to compare with, because 0 and 0 would say
// that the branch is up to date.
type branchInfo struct {
	Name         string `json:"name"`
	SHA          string `json:"sha"`
	Upstream     string `json:"upstream,omitempty"`
	Ahead        *int   `json:"ahead"`
	Behind       *int   `json:"behind"`
	ComparedWith string `json:"compared_with,omitempty"`
	Gone         bool   `json:"upstream_gone,omitempty"`
	Current      bool   `json:"current"`
	Date         string `json:"date"`
	Subject      string `json:"subject"`
}

const branchFormat = "--format=%(refname:lstrip=2)%00%(objectname)%00%(upstream:short)%00%(upstream:track,nobracket)%00%(HEAD)%00%(committerdate:iso-strict)%00%(contents:subject)"

func parseBranches(raw string) []branchInfo {
	var list []branchInfo
	for _, l := range nonEmptyLines(raw) {
		f := strings.SplitN(l, "\x00", 7)
		if len(f) != 7 {
			continue
		}
		b := branchInfo{Name: f[0], SHA: f[1], Upstream: f[2], Current: f[4] == "*", Date: f[5], Subject: f[6]}
		ahead, behind := 0, 0
		for _, part := range strings.Split(f[3], ",") {
			part = strings.TrimSpace(part)
			switch {
			case part == "gone":
				b.Gone = true
			case strings.HasPrefix(part, "ahead "):
				ahead = atoi(strings.TrimPrefix(part, "ahead "))
			case strings.HasPrefix(part, "behind "):
				behind = atoi(strings.TrimPrefix(part, "behind "))
			}
		}
		if b.Upstream != "" && !b.Gone {
			b.Ahead, b.Behind, b.ComparedWith = &ahead, &behind, b.Upstream
		}
		list = append(list, b)
	}
	return list
}

func (s *service) listBranches(ctx context.Context, _ *contract.Call, r *repo, in listBranchesIn) contract.Result {
	var namespaces []string
	switch in.Scope {
	case "remote":
		namespaces = []string{"refs/remotes/"}
	case "all":
		namespaces = []string{"refs/heads/", "refs/remotes/"}
	default:
		namespaces = []string{"refs/heads/"}
	}
	limit := atLeast(in.Limit, 100)
	count := limit + 1
	if in.Scope != "" && in.Scope != "local" {
		names, _ := r.remotes(ctx)
		count += len(names)
	}
	args := []string{"for-each-ref", "--sort=-committerdate", fmt.Sprintf("--count=%d", count), branchFormat}
	if in.Pattern != "" {
		if e := checkPattern(in.Pattern); e != nil {
			return contract.Fail("Invalid pattern", e)
		}
		for _, ns := range namespaces {
			args = append(args, ns+in.Pattern)
		}
	} else {
		args = append(args, namespaces...)
	}
	out, err := r.read(ctx, args...)
	if err != nil {
		return contract.Fail("Could not list the branches", err)
	}
	var branches []branchInfo
	for _, b := range parseBranches(out.stdout) {
		if !strings.HasSuffix(b.Name, "/HEAD") {
			branches = append(branches, b)
		}
	}
	branches, truncated := limitList(branches, limit)
	if in.Base != "" {
		base, err := r.commitOf(ctx, in.Base)
		if err != nil {
			return contract.Fail("Invalid base", err)
		}
		for i := range branches {
			b := &branches[i]
			b.Ahead, b.Behind, b.ComparedWith = nil, nil, ""
			counts, err := r.try(ctx, spec{args: []string{"rev-list", "--left-right", "--count", base + "..." + b.SHA}, readOnly: true})
			if f := strings.Fields(counts.stdout); err == nil && !counts.failed() && len(f) == 2 {
				behind, ahead := atoi(f[0]), atoi(f[1])
				b.Ahead, b.Behind, b.ComparedWith = &ahead, &behind, in.Base
			}
		}
	}
	return contract.OK(fmt.Sprintf("%d branch(es)", len(branches)), map[string]any{"branches": orEmpty(branches), "truncated": truncated})
}

type compareIn struct {
	target
	Base           string `json:"base" jsonschema:"the branch or revision to compare against"`
	Head           string `json:"head" jsonschema:"the branch or revision that has the new work"`
	IncludeCommits *bool  `json:"include_commits,omitempty" jsonschema:"list the commits that head has and base lacks; default true"`
	Limit          int    `json:"limit,omitempty" jsonschema:"most commits and files to list; default 50"`
}

func (s *service) compareBranches(ctx context.Context, _ *contract.Call, r *repo, in compareIn) contract.Result {
	base, err := r.commitOf(ctx, in.Base)
	if err != nil {
		return contract.Fail("Invalid base", err)
	}
	head, err := r.commitOf(ctx, in.Head)
	if err != nil {
		return contract.Fail("Invalid head", err)
	}
	counts, err := r.read(ctx, "rev-list", "--left-right", "--count", base+"..."+head)
	if err != nil {
		return contract.Fail("Could not compare", err)
	}
	var behind, ahead int
	if f := strings.Fields(counts.stdout); len(f) == 2 {
		behind, ahead = atoi(f[0]), atoi(f[1])
	}
	mergeBase := ""
	if mb, e := r.try(ctx, spec{args: []string{"merge-base", base, head}, readOnly: true}); e == nil && !mb.failed() {
		mergeBase = strings.TrimSpace(mb.stdout)
	}
	limit := atLeast(in.Limit, 50)
	data := map[string]any{"base": base, "head": head, "merge_base": mergeBase, "ahead": ahead, "behind": behind, "can_fast_forward": mergeBase == base && base != head}
	if mergeBase != "" {
		files, total, truncated, err := r.boundedChanges(ctx, []string{"diff", mergeBase, head}, limit)
		if err != nil {
			return contract.Fail("Could not compare", err)
		}
		data["files"], data["files_truncated"], data["totals"] = orEmpty(files), truncated, total
	}
	if in.IncludeCommits == nil || *in.IncludeCommits {
		out, err := r.read(ctx, "log", fmt.Sprintf("-n%d", limit+1), "--format="+commitFormat, "--end-of-options", base+".."+head)
		if err != nil {
			return contract.Fail("Could not compare", err)
		}
		commits, truncated := limitList(parseCommits(out.stdout), limit)
		data["commits"], data["commits_truncated"] = orEmpty(commits), truncated
	}
	return contract.OK(fmt.Sprintf("head is %d ahead and %d behind base", ahead, behind), data)
}

type remoteInfo struct {
	Name     string `json:"name"`
	FetchURL string `json:"fetch_url"`
	PushURL  string `json:"push_url"`
}

func (s *service) listRemotes(ctx context.Context, _ *contract.Call, r *repo, _ repoOnly) contract.Result {
	out, err := r.read(ctx, "remote", "-v")
	if err != nil {
		return contract.Fail("Could not list the remotes", err)
	}
	byName := map[string]*remoteInfo{}
	var order []string
	for _, l := range nonEmptyLines(out.stdout) {
		name, rest, ok := strings.Cut(l, "\t")
		if !ok {
			continue
		}
		url, kind, _ := strings.Cut(rest, " ")
		if byName[name] == nil {
			byName[name] = &remoteInfo{Name: name}
			order = append(order, name)
		}
		if strings.Contains(kind, "push") {
			byName[name].PushURL = redact(url)
		} else {
			byName[name].FetchURL = redact(url)
		}
	}
	list := make([]remoteInfo, 0, len(order))
	for _, n := range order {
		list = append(list, *byName[n])
	}
	return contract.OK(fmt.Sprintf("%d remote(s)", len(list)), map[string]any{"remotes": list})
}

type listTagsIn struct {
	target
	Pattern string `json:"pattern,omitempty" jsonschema:"only names that match, such as v1.*"`
	Limit   int    `json:"limit,omitempty" jsonschema:"most tags, newest first; default 100"`
}

type tagInfo struct {
	Name      string `json:"name"`
	SHA       string `json:"sha"`
	Annotated bool   `json:"annotated"`
	Date      string `json:"date"`
	Subject   string `json:"subject"`
}

func (s *service) listTags(ctx context.Context, _ *contract.Call, r *repo, in listTagsIn) contract.Result {
	pattern := "refs/tags/"
	if in.Pattern != "" {
		if e := checkPattern(in.Pattern); e != nil {
			return contract.Fail("Invalid pattern", e)
		}
		pattern += in.Pattern
	}
	format := "--format=%(refname:lstrip=2)%00%(objectname)%00%(objecttype)%00%(*objectname)%00%(creatordate:iso-strict)%00%(contents:subject)"
	limit := atLeast(in.Limit, 100)
	out, err := r.read(ctx, "for-each-ref", "--sort=-creatordate", fmt.Sprintf("--count=%d", limit+1), format, pattern)
	if err != nil {
		return contract.Fail("Could not list the tags", err)
	}
	var tags []tagInfo
	for _, l := range nonEmptyLines(out.stdout) {
		f := strings.SplitN(l, "\x00", 6)
		if len(f) != 6 {
			continue
		}
		t := tagInfo{Name: f[0], SHA: f[1], Annotated: f[2] == "tag", Date: f[4], Subject: f[5]}
		if t.Annotated && f[3] != "" {
			t.SHA = f[3]
		}
		tags = append(tags, t)
	}
	tags, truncated := limitList(tags, limit)
	return contract.OK(fmt.Sprintf("%d tag(s)", len(tags)), map[string]any{"tags": orEmpty(tags), "truncated": truncated})
}

type stashInfo struct {
	Stash   string `json:"stash"`
	SHA     string `json:"sha"`
	Message string `json:"message"`
	Date    string `json:"date"`
	// Branch is the branch the stash was made on; empty for a detached HEAD.
	Branch string `json:"branch"`
}

// stashBranch reads the branch from the subject of a stash entry, "WIP on <branch>: ..." or
// "On <branch>: <message>". A detached HEAD gives "(no branch)" and an empty branch here.
func stashBranch(subject string) string {
	for _, prefix := range []string{"WIP on ", "On "} {
		if rest, ok := strings.CutPrefix(subject, prefix); ok {
			branch, _, found := strings.Cut(rest, ": ")
			if !found || branch == "(no branch)" {
				return ""
			}
			return branch
		}
	}
	return ""
}

func (s *service) listStashes(ctx context.Context, _ *contract.Call, r *repo, _ repoOnly) contract.Result {
	out, err := r.read(ctx, "stash", "list", "--format=%gd%x00%H%x00%cI%x00%gs")
	if err != nil {
		return contract.Fail("Could not list the stashes", err)
	}
	var stashes []stashInfo
	for _, l := range nonEmptyLines(out.stdout) {
		f := strings.SplitN(l, "\x00", 4)
		if len(f) == 4 {
			stashes = append(stashes, stashInfo{Stash: f[0], SHA: f[1], Date: f[2], Message: f[3], Branch: stashBranch(f[3])})
		}
	}
	return contract.OK(fmt.Sprintf("%d stash(es)", len(stashes)), map[string]any{"stashes": orEmpty(stashes)})
}

type worktreeInfo struct {
	Path     string `json:"path"`
	Head     string `json:"head"`
	Branch   string `json:"branch,omitempty"`
	Detached bool   `json:"detached"`
	Bare     bool   `json:"bare,omitempty"`
	Locked   bool   `json:"locked"`
	Prunable bool   `json:"prunable"`
	abs      string
}

func parseWorktrees(raw string) []worktreeInfo {
	var list []worktreeInfo
	var cur *worktreeInfo
	for _, field := range strings.Split(raw, "\x00") {
		if field == "" {
			cur = nil
			continue
		}
		key, value, _ := strings.Cut(field, " ")
		if key == "worktree" {
			list = append(list, worktreeInfo{abs: value})
			cur = &list[len(list)-1]
			continue
		}
		if cur == nil {
			continue
		}
		switch key {
		case "HEAD":
			cur.Head = value
		case "branch":
			cur.Branch = strings.TrimPrefix(value, "refs/heads/")
		case "detached":
			cur.Detached = true
		case "bare":
			cur.Bare = true
		case "locked":
			cur.Locked = true
		case "prunable":
			cur.Prunable = true
		}
	}
	return list
}

func (r *repo) worktrees(ctx context.Context) ([]worktreeInfo, *contract.Error) {
	out, err := r.read(ctx, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return nil, err
	}
	list := parseWorktrees(out.stdout)
	for i := range list {
		list[i].Path = r.s.display(list[i].abs)
	}
	return list, nil
}

func (s *service) listWorktrees(ctx context.Context, _ *contract.Call, r *repo, _ repoOnly) contract.Result {
	list, err := r.worktrees(ctx)
	if err != nil {
		return contract.Fail("Could not list the worktrees", err)
	}
	return contract.OK(fmt.Sprintf("%d worktree(s)", len(list)), map[string]any{"worktrees": list})
}

func (s *service) registerBranchTools() {
	addTool(s, contract.Tool{Name: "git_list_branches", Title: "List branches", Idempotent: true,
		Description: "Lists local, remote or all branches, newest commit first, with sha, upstream, whether it is the current branch, date and subject. " +
			"ahead and behind count against the upstream of each branch, and are null for a branch without one; pass base, such as main, to count every branch against it. " +
			"Filter with a pattern such as feature/*. Returns at most limit branches (default 100, max 1000) and says truncated."},
		s.listBranches, contract.At("scope", contract.Enum("local", "remote", "all")), contract.At("limit", contract.Range(1, 1000)))
	addTool(s, contract.Tool{Name: "git_compare_branches", Title: "Compare branches", Idempotent: true,
		Description: "Compares two branches or revisions: the merge base, how many commits head is ahead of and behind base, whether merging head into base would be a fast-forward, " +
			"the commits that head adds and the files that changed since the merge base. Lists are cut at limit (default 50, max 500)."},
		s.compareBranches, contract.At("limit", contract.Range(1, 500)))
	addTool(s, contract.Tool{Name: "git_list_remotes", Title: "List remotes", Idempotent: true,
		Description: "Lists the remotes with their fetch and push URLs. Credentials in a URL are hidden."},
		s.listRemotes)
	addTool(s, contract.Tool{Name: "git_list_tags", Title: "List tags", Idempotent: true,
		Description: "Lists tags, newest first, with the commit sha, whether the tag is annotated, date and subject. Returns at most limit tags (default 100, max 1000)."},
		s.listTags, contract.At("limit", contract.Range(1, 1000)))
	addTool(s, contract.Tool{Name: "git_list_stashes", Title: "List stashes", Idempotent: true,
		Description: "Lists the stash entries as stash@{n} with sha, message, date and the branch each was made on. The stash stack is shared by every worktree of the repository."},
		s.listStashes)
	addTool(s, contract.Tool{Name: "git_list_worktrees", Title: "List worktrees", Idempotent: true,
		Description: "Lists the worktrees of the repository with path, HEAD sha, branch, and whether each is detached, locked or prunable."},
		s.listWorktrees)
	s.registerBranchWriteTools()
}
