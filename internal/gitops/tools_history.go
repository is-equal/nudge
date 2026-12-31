package gitops

import (
	"context"
	"fmt"
	"strings"

	"github.com/is-equal/nudge/internal/contract"
)

type logIn struct {
	target
	Revision string   `json:"revision,omitempty" jsonschema:"branch, tag, sha or range such as main..feature; default HEAD"`
	Paths    []string `json:"paths,omitempty" jsonschema:"only commits that touch these paths, relative to the repository top level"`
	Author   string   `json:"author,omitempty" jsonschema:"only commits whose author matches this text"`
	Since    string   `json:"since,omitempty" jsonschema:"only commits after this date, such as 2026-01-31 or 2.weeks.ago"`
	Until    string   `json:"until,omitempty" jsonschema:"only commits before this date"`
	Grep     string   `json:"grep,omitempty" jsonschema:"only commits whose message contains this fixed text"`
	Merges   string   `json:"merges,omitempty" jsonschema:"include (default), exclude or only merge commits"`
	Limit    int      `json:"limit,omitempty" jsonschema:"most commits to return; default 20"`
	Skip     int      `json:"skip,omitempty" jsonschema:"commits to skip, for paging"`
	Detail   string   `json:"detail,omitempty" jsonschema:"full (default), or short: only the short sha and the subject of each commit"`
}

// shortCommitSummary is a commit of a log with detail short, for a caller that only compares titles.
type shortCommitSummary struct {
	Short   string `json:"short"`
	Subject string `json:"subject"`
}

type commitSummary struct {
	SHA     string   `json:"sha"`
	Short   string   `json:"short"`
	Author  string   `json:"author"`
	Date    string   `json:"date"`
	Subject string   `json:"subject"`
	Parents []string `json:"parents"`
}

const commitFormat = "%x1e%H%x00%h%x00%an <%ae>%x00%aI%x00%P%x00%s"

func parseCommits(raw string) []commitSummary {
	var commits []commitSummary
	for _, rec := range strings.Split(raw, "\x1e") {
		f := strings.SplitN(strings.TrimSpace(rec), "\x00", 6)
		if len(f) != 6 {
			continue
		}
		commits = append(commits, commitSummary{SHA: f[0], Short: f[1], Author: f[2], Date: f[3], Parents: orEmpty(strings.Fields(f[4])), Subject: strings.TrimSpace(f[5])})
	}
	return commits
}

func freeText(name, value string) *contract.Error {
	if len(value) > 200 || strings.ContainsRune(value, 0) {
		return contract.Errorf(contract.InvalidArgument, "%s is too long or has a NUL byte", name)
	}
	return nil
}

func (s *service) getLog(ctx context.Context, _ *contract.Call, r *repo, in logIn) contract.Result {
	rev := in.Revision
	if rev == "" {
		rev = "HEAD"
	}
	if e := checkRevision(rev); e != nil {
		return contract.Fail("Invalid revision", e)
	}
	if rev == "HEAD" && r.head(ctx) == "" {
		return contract.OK("The repository has no commits yet", map[string]any{"commits": []commitSummary{}, "truncated": false})
	}
	paths, e := r.repoPaths(in.Paths)
	if e != nil {
		return contract.Fail("Invalid path", e)
	}
	limit := atLeast(in.Limit, 20)
	args := []string{"log", fmt.Sprintf("-n%d", limit+1), "--format=" + commitFormat}
	if in.Skip > 0 {
		args = append(args, fmt.Sprintf("--skip=%d", in.Skip))
	}
	for _, f := range []struct{ name, flag, value string }{{"author", "--author=", in.Author}, {"since", "--since=", in.Since}, {"until", "--until=", in.Until}, {"grep", "--grep=", in.Grep}} {
		if err := freeText(f.name, f.value); err != nil {
			return contract.Fail("Invalid filter", err)
		}
		if f.value != "" {
			args = append(args, f.flag+f.value)
		}
	}
	if in.Grep != "" {
		args = append(args, "--fixed-strings")
	}
	switch in.Merges {
	case "exclude":
		args = append(args, "--no-merges")
	case "only":
		args = append(args, "--merges")
	}
	args = append(args, "--end-of-options", rev)
	out, err := r.run(ctx, spec{args: args, paths: paths, readOnly: true})
	if err != nil {
		return contract.Fail("Could not read the log", err)
	}
	commits, truncated := limitList(parseCommits(out.stdout), limit)
	var list any = orEmpty(commits)
	if in.Detail == "short" {
		short := make([]shortCommitSummary, len(commits))
		for i, c := range commits {
			short[i] = shortCommitSummary{Short: c.Short, Subject: c.Subject}
		}
		list = short
	}
	return contract.OK(fmt.Sprintf("%d commit(s)", len(commits)), map[string]any{"commits": list, "truncated": truncated})
}

type reflogIn struct {
	target
	Ref   string `json:"ref,omitempty" jsonschema:"reference whose history to read; default HEAD"`
	Limit int    `json:"limit,omitempty" jsonschema:"most entries; default 30"`
}

func (s *service) getReflog(ctx context.Context, _ *contract.Call, r *repo, in reflogIn) contract.Result {
	ref := in.Ref
	if ref == "" {
		ref = "HEAD"
	}
	if e := checkRevision(ref); e != nil {
		return contract.Fail("Invalid reference", e)
	}
	limit := atLeast(in.Limit, 30)
	entries, err := r.reflog(ctx, ref, limit+1)
	if err != nil {
		return contract.Fail("Could not read the reflog", err)
	}
	entries, truncated := limitList(entries, limit)
	return contract.OK(fmt.Sprintf("%d reflog entr(ies)", len(entries)), map[string]any{"entries": orEmpty(entries), "truncated": truncated})
}

func (r *repo) reflog(ctx context.Context, ref string, limit int) ([]reflogEntry, *contract.Error) {
	out, err := r.try(ctx, spec{args: []string{"reflog", "show", "--date=iso-strict", "--format=%H%x00%gd%x00%gs", fmt.Sprintf("-n%d", limit), "--end-of-options", ref}, readOnly: true})
	if err != nil {
		return nil, err
	}
	if out.failed() {
		if strings.Contains(out.stderr, "does not have any commits yet") || strings.Contains(out.stderr, "unknown revision") && ref == "HEAD" {
			return nil, nil
		}
		return nil, r.fail(ctx, out)
	}
	return parseReflog(out.stdout, strings.SplitN(ref, "@", 2)[0]), nil
}

type blameIn struct {
	target
	Path        string `json:"path" jsonschema:"file to blame, relative to the repository top level"`
	Revision    string `json:"revision,omitempty" jsonschema:"commit to blame from; default is the working tree"`
	StartLine   int    `json:"start_line,omitempty" jsonschema:"first line, 1-based; default 1"`
	EndLine     int    `json:"end_line,omitempty" jsonschema:"last line; at most 400 lines per call"`
	IncludeText bool   `json:"include_text,omitempty" jsonschema:"also return the text of each line; default false"`
}

const maxBlameLines = 400

func (s *service) getBlame(ctx context.Context, _ *contract.Call, r *repo, in blameIn) contract.Result {
	path, e := r.repoPath(in.Path)
	if e != nil {
		return contract.Fail("Invalid path", e)
	}
	if in.IncludeText && r.secrets(ctx).Match(path) {
		return contract.Fail("Secret file", r.secretRefusal(ctx, path))
	}
	start := atLeast(in.StartLine, 1)
	rangeArg := fmt.Sprintf("-L%d,+%d", start, maxBlameLines)
	if in.EndLine > 0 {
		if in.EndLine < start || in.EndLine-start+1 > maxBlameLines {
			return contract.Fail("Invalid line range", contract.Errorf(contract.InvalidArgument, "the range must be 1 to %d lines and end_line must not be before start_line", maxBlameLines))
		}
		rangeArg = fmt.Sprintf("-L%d,%d", start, in.EndLine)
	}
	args := []string{"blame", "--porcelain", rangeArg}
	if in.Revision != "" {
		sha, err := r.commitOf(ctx, in.Revision)
		if err != nil {
			return contract.Fail("Invalid revision", err)
		}
		args = append(args, sha)
	}
	out, err := r.run(ctx, spec{args: args, paths: []string{path}, filePaths: true, readOnly: true})
	if err != nil {
		return contract.Fail("Could not blame the file", err)
	}
	hunks := parseBlame(out.stdout, in.IncludeText)
	return contract.OK(fmt.Sprintf("%d hunk(s)", len(hunks)), map[string]any{"path": path, "hunks": orEmpty(hunks), "max_lines_per_call": maxBlameLines})
}

func (s *service) registerHistoryTools() {
	addTool(s, contract.Tool{Name: "git_get_log", Title: "Get commit log", Idempotent: true,
		Description: "Lists commits, newest first, from a revision. Filter by paths, author, dates, message text or merge commits. " +
			"Returns sha, short sha, author, ISO date, subject and parents, or with detail short only the short sha and the subject. " +
			"Returns at most limit commits (default 20, max 200) and says truncated; use skip to page."},
		s.getLog, contract.At("limit", contract.Range(1, 200)), contract.At("skip", contract.Range(0, 100000)), contract.At("detail", contract.Enum("full", "short")),
		contract.At("paths", contract.Items(1, 100)), contract.At("merges", contract.Enum("include", "exclude", "only")))
	addTool(s, contract.Tool{Name: "git_get_reflog", Title: "Get reflog", Idempotent: true,
		Description: "Lists where HEAD or a branch pointed before, newest first, as selector (HEAD@{n}), sha, action and date. " +
			"Use it to find a commit after a reset, a rebase or an amend. Returns at most limit entries (default 30, max 200)."},
		s.getReflog, contract.At("limit", contract.Range(1, 200)))
	addTool(s, contract.Tool{Name: "git_get_blame", Title: "Get blame", Idempotent: true,
		Description: "Shows which commit last changed each line of a file, grouped in hunks with author, date and summary. " +
			"At most 400 lines per call; pass start_line and end_line for more. Add include_text to get the lines themselves."},
		s.getBlame, contract.At("start_line", contract.Range(1, 10000000)), contract.At("end_line", contract.Range(1, 10000000)))
	s.registerSearchTool()
	s.registerShowDiffTools()
}
