package gitops_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/is-equal/nudge/internal/contract"
)

func TestStatusReportsStagedUnstagedUntrackedAndTheBranch(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	write(t, dir, "a.txt", "changed\n")
	write(t, dir, "staged.txt", "s\n")
	git(t, dir, "add", "staged.txt")
	write(t, dir, "new.txt", "n\n")
	r := ok(t, connect(t, dir), "git_get_status", args{})
	var st struct {
		Branch    string `json:"branch"`
		Staged    []struct{ Path, Status string }
		Unstaged  []struct{ Path, Status string }
		Untracked []struct{ Path string }
		Head      struct{ Subject string }
		InProg    string         `json:"in_progress"`
		Counts    map[string]int `json:"counts"`
	}
	r.DataInto(t, &st)
	if st.Branch != "main" || len(st.Staged) != 1 || st.Staged[0].Path != "staged.txt" || st.Staged[0].Status != "added" {
		t.Fatalf("staged wrong: %+v", st)
	}
	if len(st.Unstaged) != 1 || st.Unstaged[0].Status != "modified" || len(st.Untracked) != 1 || st.Head.Subject != "feat: add a" || st.InProg != "none" {
		t.Fatalf("unexpected status: %+v", st)
	}
}

func TestStatusOfARepositoryWithoutCommitsHasNoHead(t *testing.T) {
	t.Parallel()
	dir := newRepo(t)
	r := ok(t, connect(t, dir), "git_get_status", args{})
	if !strings.Contains(string(r.Data), `"head":null`) {
		t.Fatalf("want a null head: %s", r.Data)
	}
	if log := ok(t, connect(t, dir), "git_get_log", args{}); !strings.Contains(string(log.Data), `"commits":[]`) {
		t.Fatalf("want an empty log: %s", log.Data)
	}
}

func TestLogFiltersByPathAndAuthorAndPages(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	commitFile(t, dir, "b.txt", "b\n", "feat: add b")
	commitFile(t, dir, "c.txt", "c\n", "fix: add c")
	c := connect(t, dir)
	subjects := func(a args) []string {
		var d struct{ Commits []struct{ Subject string } }
		ok(t, c, "git_get_log", a).DataInto(t, &d)
		var s []string
		for _, x := range d.Commits {
			s = append(s, x.Subject)
		}
		return s
	}
	if got := subjects(args{"paths": []string{"b.txt"}}); len(got) != 1 || got[0] != "feat: add b" {
		t.Fatalf("path filter: %v", got)
	}
	if got := subjects(args{"grep": "fix:"}); len(got) != 1 || got[0] != "fix: add c" {
		t.Fatalf("grep filter: %v", got)
	}
	if got := subjects(args{"limit": 1, "skip": 1}); len(got) != 1 || got[0] != "feat: add b" {
		t.Fatalf("paging: %v", got)
	}
	r := ok(t, c, "git_get_log", args{"limit": 2})
	if !field[bool](t, r, "truncated") {
		t.Fatalf("want truncated")
	}
	short := ok(t, c, "git_get_log", args{"limit": 1, "detail": "short"})
	if data := string(short.Data); !strings.Contains(data, `"subject":"fix: add c"`) || !strings.Contains(data, `"short"`) ||
		strings.Contains(data, `"author"`) || strings.Contains(data, `"sha"`) {
		t.Fatalf("detail short gives only the short sha and the subject: %s", data)
	}
}

func TestADiffOfTheWorkingTreeNamesTheNewFilesThatItLeavesOut(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	write(t, dir, "a.txt", "one\ntwo\nchanged\n")
	write(t, dir, "docs/new.md", "# New\n")
	c := connect(t, dir)
	var d struct {
		Untracked      []string
		UntrackedCount int `json:"untracked_count"`
	}
	r := ok(t, c, "git_get_diff", args{"scope": "all_uncommitted", "detail": "patch"})
	r.DataInto(t, &d)
	if len(d.Untracked) != 1 || d.Untracked[0] != "docs/new.md" || d.UntrackedCount != 1 || len(r.Warnings) != 1 || !strings.Contains(r.Warnings[0], "1 untracked") {
		t.Fatalf("the diff must name the new file: %s %v", r.Data, r.Warnings)
	}
	git(t, dir, "add", "--", "docs/new.md")
	if r := ok(t, c, "git_get_diff", args{"scope": "all_uncommitted"}); len(r.Warnings) != 0 || strings.Contains(string(r.Data), "untracked") {
		t.Fatalf("a staged new file is in the diff, so nothing is left out: %s %v", r.Data, r.Warnings)
	}
}

func TestBranchesCountAheadAndBehindOnlyAgainstSomething(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	git(t, dir, "switch", "-q", "-c", "feature")
	commitFile(t, dir, "f.txt", "f\n", "feat: f")
	git(t, dir, "switch", "-q", "main")
	commitFile(t, dir, "m.txt", "m\n", "feat: m")
	c := connect(t, dir)
	type branch struct {
		Name          string
		Ahead, Behind *int
		ComparedWith  string `json:"compared_with"`
	}
	feature := func(a args) branch {
		var d struct{ Branches []branch }
		ok(t, c, "git_list_branches", a).DataInto(t, &d)
		for _, b := range d.Branches {
			if b.Name == "feature" {
				return b
			}
		}
		t.Fatalf("no branch feature: %+v", d)
		return branch{}
	}
	if b := feature(args{}); b.Ahead != nil || b.Behind != nil || b.ComparedWith != "" {
		t.Fatalf("a branch without an upstream has nothing to count against: %+v", b)
	}
	if b := feature(args{"base": "main"}); b.Ahead == nil || *b.Ahead != 1 || *b.Behind != 1 || b.ComparedWith != "main" {
		t.Fatalf("against main the branch is 1 ahead and 1 behind: %+v", b)
	}
	wantCode(t, c.Call("git_list_branches", args{"base": "nope"}), contract.ResourceNotFound)
}

func TestShowCommitsReadsFilesPatchAndFailsOnlyTheBadRevision(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	commitFile(t, dir, "b.txt", "b1\nb2\n", "feat: add b")
	c := connect(t, dir)
	r := c.Call("git_show_commits", args{"revisions": []string{"HEAD", "nope"}, "detail": "patch"})
	wantCode(t, r, contract.ResourceNotFound)
	var d struct {
		Results []struct {
			OK     bool
			Commit struct {
				Message string
				Files   []struct {
					Path      string
					Additions int
				}
				Patch  string
				Signed bool
			}
		}
	}
	r.DataInto(t, &d)
	if len(d.Results) != 2 || !d.Results[0].OK || d.Results[1].OK {
		t.Fatalf("want one good and one bad: %+v", d.Results)
	}
	got := d.Results[0].Commit
	if got.Message != "feat: add b" || got.Files[0].Path != "b.txt" || got.Files[0].Additions != 2 || !strings.Contains(got.Patch, "+b2") || got.Signed {
		t.Fatalf("unexpected commit: %+v", got)
	}
}

func TestShowCommitsCutsAPatchAtTheBudgetAndSaysSo(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	commitFile(t, dir, "big.txt", strings.Repeat("line of text\n", 500), "feat: big")
	r := ok(t, connect(t, dir), "git_show_commits", args{"revisions": []string{"HEAD"}, "detail": "patch", "max_patch_bytes": 1024})
	var d struct {
		Results []struct {
			Commit struct {
				Patch          string
				PatchTruncated bool `json:"patch_truncated"`
			}
		}
	}
	r.DataInto(t, &d)
	if p := d.Results[0].Commit; !p.PatchTruncated || len(p.Patch) > 1024 {
		t.Fatalf("want a cut patch, got %d bytes truncated=%v", len(p.Patch), p.PatchTruncated)
	}
}

func TestDiffScopesSeparateStagedUnstagedAndCommits(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	first := git(t, dir, "rev-parse", "HEAD")
	second := commitFile(t, dir, "b.txt", "b\n", "feat: b")
	write(t, dir, "a.txt", "changed\n")
	write(t, dir, "b.txt", "staged\n")
	git(t, dir, "add", "b.txt")
	c := connect(t, dir)
	files := func(a args) []string {
		var d struct{ Files []struct{ Path string } }
		ok(t, c, "git_get_diff", a).DataInto(t, &d)
		var s []string
		for _, f := range d.Files {
			s = append(s, f.Path)
		}
		return s
	}
	if got := files(args{"scope": "unstaged"}); len(got) != 1 || got[0] != "a.txt" {
		t.Fatalf("unstaged: %v", got)
	}
	if got := files(args{"scope": "staged"}); len(got) != 1 || got[0] != "b.txt" {
		t.Fatalf("staged: %v", got)
	}
	if got := files(args{"scope": "all_uncommitted"}); len(got) != 2 {
		t.Fatalf("all: %v", got)
	}
	if got := files(args{"scope": "commits", "from": first, "to": second}); len(got) != 1 || got[0] != "b.txt" {
		t.Fatalf("commits: %v", got)
	}
	wantCode(t, c.Call("git_get_diff", args{"scope": "commits"}), contract.InvalidArgument)
}

func TestBlameGroupsLinesByCommit(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	write(t, dir, "a.txt", "one\nTWO\nthree\n")
	git(t, dir, "commit", "-q", "-am", "fix: change two")
	r := ok(t, connect(t, dir), "git_get_blame", args{"path": "a.txt", "include_text": true})
	var d struct {
		Hunks []struct {
			Start, End int
			Summary    string
			Lines      []string
		}
	}
	r.DataInto(t, &d)
	if len(d.Hunks) != 3 || d.Hunks[1].Summary != "fix: change two" || d.Hunks[1].Lines[0] != "TWO" || d.Hunks[0].Summary != "feat: add a" {
		t.Fatalf("unexpected hunks: %+v", d.Hunks)
	}
	wantCode(t, connect(t, dir).Call("git_get_blame", args{"path": "a.txt", "start_line": 1, "end_line": 500}), contract.InvalidArgument)
}

func TestReflogListsTheMovesOfHead(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	commitFile(t, dir, "b.txt", "b\n", "feat: b")
	git(t, dir, "reset", "-q", "--hard", "HEAD~1")
	r := ok(t, connect(t, dir), "git_get_reflog", args{})
	var d struct {
		Entries []struct{ Selector, Action string }
	}
	r.DataInto(t, &d)
	if len(d.Entries) < 3 || d.Entries[0].Selector != "HEAD@{0}" || d.Entries[0].Action != "reset" {
		t.Fatalf("unexpected reflog: %+v", d.Entries)
	}
}

func TestBranchListAndCompareReportAheadAndBehind(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	git(t, dir, "switch", "-q", "-c", "feature")
	commitFile(t, dir, "f.txt", "f\n", "feat: f")
	git(t, dir, "switch", "-q", "main")
	commitFile(t, dir, "m.txt", "m\n", "feat: m")
	c := connect(t, dir)
	var list struct {
		Branches []struct {
			Name    string
			Current bool
		}
	}
	ok(t, c, "git_list_branches", args{}).DataInto(t, &list)
	if len(list.Branches) != 2 {
		t.Fatalf("want two branches: %+v", list)
	}
	r := ok(t, c, "git_compare_branches", args{"base": "main", "head": "feature"})
	var d struct {
		Ahead, Behind  int
		CanFastForward bool `json:"can_fast_forward"`
		Commits        []any
	}
	r.DataInto(t, &d)
	if d.Ahead != 1 || d.Behind != 1 || d.CanFastForward || len(d.Commits) != 1 {
		t.Fatalf("unexpected comparison: %+v", d)
	}
}

func TestRemotesHideCredentialsInUrls(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	git(t, dir, "remote", "add", "origin", "https://user:s3cret@example.com/repo.git")
	r := ok(t, connect(t, dir), "git_list_remotes", args{})
	if strings.Contains(string(r.Data), "s3cret") || !strings.Contains(string(r.Data), "https://***@example.com/repo.git") {
		t.Fatalf("credentials leaked or url missing: %s", r.Data)
	}
}

func TestTagsAndStashesAreListed(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	git(t, dir, "tag", "-a", "v1", "-m", "release one")
	git(t, dir, "tag", "light")
	write(t, dir, "a.txt", "dirty\n")
	git(t, dir, "stash", "push", "-q", "-m", "wip")
	c := connect(t, dir)
	var tags struct {
		Tags []struct {
			Name      string
			Annotated bool
		}
	}
	ok(t, c, "git_list_tags", args{}).DataInto(t, &tags)
	annotated := map[string]bool{}
	for _, tg := range tags.Tags {
		annotated[tg.Name] = tg.Annotated
	}
	if !annotated["v1"] || annotated["light"] || len(annotated) != 2 {
		t.Fatalf("unexpected tags: %v", annotated)
	}
	var stashes struct {
		Stashes []struct{ Stash, Message string }
	}
	ok(t, c, "git_list_stashes", args{}).DataInto(t, &stashes)
	if len(stashes.Stashes) != 1 || stashes.Stashes[0].Stash != "stash@{0}" || !strings.Contains(stashes.Stashes[0].Message, "wip") {
		t.Fatalf("unexpected stashes: %+v", stashes)
	}
}

func TestStatusReportsRenamesConflictsAndAheadBehindOfTheUpstream(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	withRemote(t, dir)
	commitFile(t, dir, "local.txt", "l\n", "feat: local")
	git(t, dir, "mv", "a.txt", "renamed file.txt")
	r := ok(t, connect(t, dir), "git_get_status", args{})
	var st struct {
		Upstream string
		Ahead    int
		Behind   int
		Staged   []struct {
			Path, Status string
			RenamedFrom  string `json:"renamed_from"`
		}
	}
	r.DataInto(t, &st)
	if st.Upstream != "origin/main" || st.Ahead != 1 || st.Behind != 0 {
		t.Fatalf("upstream state: %+v", st)
	}
	if len(st.Staged) != 1 || st.Staged[0].Status != "renamed" || st.Staged[0].Path != "renamed file.txt" || st.Staged[0].RenamedFrom != "a.txt" {
		t.Fatalf("rename: %+v", st.Staged)
	}
}

func TestStatusNamesTheKindOfEachConflict(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	git(t, dir, "switch", "-q", "-c", "feature")
	git(t, dir, "rm", "-q", "a.txt")
	git(t, dir, "commit", "-q", "-m", "feat: delete a")
	git(t, dir, "switch", "-q", "main")
	commitFile(t, dir, "a.txt", "one\nchanged\nthree\n", "feat: edit a")
	c := connect(t, dir)
	token := field[string](t, ok(t, c, "git_preview_merge", args{"source": "feature"}), "state_token")
	wantCode(t, c.Call("git_execute_merge", args{"source": "feature", "state_token": token}), contract.GitConflict)
	var st struct {
		Conflicted []struct{ Path, Status string }
	}
	ok(t, c, "git_get_status", args{}).DataInto(t, &st)
	if len(st.Conflicted) != 1 || st.Conflicted[0].Path != "a.txt" || st.Conflicted[0].Status != "deleted_by_them" {
		t.Fatalf("conflicted: %+v", st.Conflicted)
	}
}

func TestLogFiltersByAuthorDateAndMerges(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	commitAs := func(name, date, file string) {
		t.Helper()
		write(t, dir, file, file)
		git(t, dir, "add", file)
		git(t, dir, "commit", "-q", "--author="+name+" <"+name+"@example.com>", "--date="+date, "-m", "feat: "+file)
	}
	commitAs("Alice", "2020-01-10T12:00:00Z", "alice.txt")
	commitAs("Bob", "2020-03-10T12:00:00Z", "bob.txt")
	git(t, dir, "switch", "-q", "-c", "side")
	commitFile(t, dir, "side.txt", "s", "feat: side")
	git(t, dir, "switch", "-q", "main")
	git(t, dir, "merge", "-q", "--no-ff", "-m", "merge: side", "side")
	c := connect(t, dir)
	subjects := func(a args) []string {
		var d struct{ Commits []struct{ Subject string } }
		ok(t, c, "git_get_log", a).DataInto(t, &d)
		var s []string
		for _, x := range d.Commits {
			s = append(s, x.Subject)
		}
		return s
	}
	if got := subjects(args{"author": "Alice"}); len(got) != 1 || got[0] != "feat: alice.txt" {
		t.Fatalf("author: %v", got)
	}
	// since and until read the commit dates, which are now for every commit made here.
	if got := subjects(args{"until": "2001-01-01"}); len(got) != 0 {
		t.Fatalf("until: %v", got)
	}
	if got := subjects(args{"since": "2001-01-01", "limit": 100}); len(got) != 5 {
		t.Fatalf("since: %v", got)
	}
	if got := subjects(args{"merges": "only"}); len(got) != 1 || got[0] != "merge: side" {
		t.Fatalf("merges only: %v", got)
	}
	got := subjects(args{"merges": "exclude", "limit": 100})
	for _, s := range got {
		if s == "merge: side" {
			t.Fatalf("merges exclude kept the merge: %v", got)
		}
	}
	if len(got) != 4 {
		t.Fatalf("merges exclude: %v", got)
	}
}

func TestListBranchesByScopePatternUpstreamAndCurrent(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	withRemote(t, dir)
	git(t, dir, "branch", "feature/one")
	git(t, dir, "branch", "other")
	commitFile(t, dir, "m.txt", "m", "feat: m")
	c := connect(t, dir)
	type branch struct {
		Name          string
		Current       bool
		Upstream      string
		Ahead, Behind int
	}
	list := func(a args) []branch {
		var d struct{ Branches []branch }
		ok(t, c, "git_list_branches", a).DataInto(t, &d)
		return d.Branches
	}
	names := func(bs []branch) map[string]bool {
		m := map[string]bool{}
		for _, b := range bs {
			m[b.Name] = true
		}
		return m
	}
	local := list(args{})
	if n := names(local); len(local) != 3 || !n["main"] || !n["feature/one"] || !n["other"] {
		t.Fatalf("local: %+v", local)
	}
	for _, b := range local {
		switch b.Name {
		case "main":
			if !b.Current || b.Upstream != "origin/main" || b.Ahead != 1 || b.Behind != 0 {
				t.Fatalf("main: %+v", b)
			}
		default:
			if b.Current {
				t.Fatalf("%s must not be current", b.Name)
			}
		}
	}
	if got := list(args{"pattern": "feature/*"}); len(got) != 1 || got[0].Name != "feature/one" {
		t.Fatalf("pattern: %+v", got)
	}
	if got := names(list(args{"scope": "remote"})); !got["origin/main"] || got["main"] {
		t.Fatalf("remote: %v", got)
	}
	if got := names(list(args{"scope": "all"})); !got["origin/main"] || !got["main"] {
		t.Fatalf("all: %v", got)
	}
}

func TestCompareBranchesListsFilesAndTheMergeBase(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	base := git(t, dir, "rev-parse", "HEAD")
	git(t, dir, "switch", "-q", "-c", "feature")
	commitFile(t, dir, "f.txt", "f1\nf2\n", "feat: f")
	git(t, dir, "switch", "-q", "main")
	commitFile(t, dir, "m.txt", "m", "feat: m")
	r := ok(t, connect(t, dir), "git_compare_branches", args{"base": "main", "head": "feature"})
	var d struct {
		MergeBase string `json:"merge_base"`
		Files     []struct {
			Path      string
			Additions int
		}
	}
	r.DataInto(t, &d)
	if d.MergeBase != base || len(d.Files) != 1 || d.Files[0].Path != "f.txt" || d.Files[0].Additions != 2 {
		t.Fatalf("unexpected comparison: %s", r.Data)
	}
}

func TestDiffDetailLevelsAndThePatchCut(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	write(t, dir, "a.txt", "one\nTWO\nthree\n"+strings.Repeat("added line\n", 400))
	c := connect(t, dir)
	stat := ok(t, c, "git_get_diff", args{"scope": "unstaged", "detail": "stat"})
	if strings.Contains(string(stat.Data), `"patch"`) || strings.Contains(string(stat.Data), `"path"`) {
		t.Fatalf("stat has only totals: %s", stat.Data)
	}
	files := ok(t, c, "git_get_diff", args{"scope": "unstaged"})
	if strings.Contains(string(files.Data), `"patch"`) || !strings.Contains(string(files.Data), `"a.txt"`) {
		t.Fatalf("files has paths and no patch: %s", files.Data)
	}
	patch := ok(t, c, "git_get_diff", args{"scope": "unstaged", "detail": "patch", "max_bytes": 1024})
	var d struct {
		Patch          string
		PatchTruncated bool `json:"patch_truncated"`
	}
	patch.DataInto(t, &d)
	if !d.PatchTruncated || len(d.Patch) == 0 || len(d.Patch) > 1024 || !strings.Contains(d.Patch, "-two") {
		t.Fatalf("want a patch cut at 1024 bytes: %d bytes truncated=%v", len(d.Patch), d.PatchTruncated)
	}
	whole := ok(t, c, "git_get_diff", args{"scope": "unstaged", "detail": "patch", "max_bytes": 65536})
	d.PatchTruncated = true
	whole.DataInto(t, &d)
	if d.PatchTruncated || !strings.Contains(d.Patch, "+TWO") {
		t.Fatalf("want the whole patch: truncated=%v", d.PatchTruncated)
	}
}

func TestBlameOfALineRangeReturnsOnlyThoseLines(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	write(t, dir, "a.txt", "one\nTWO\nthree\n")
	git(t, dir, "commit", "-q", "-am", "fix: change two")
	r := ok(t, connect(t, dir), "git_get_blame", args{"path": "a.txt", "start_line": 2, "end_line": 3, "include_text": true})
	var d struct {
		Hunks []struct {
			Start, End int
			Summary    string
			Lines      []string
		}
	}
	r.DataInto(t, &d)
	if len(d.Hunks) != 2 || d.Hunks[0].Start != 2 || d.Hunks[0].Lines[0] != "TWO" || d.Hunks[1].Start != 3 || d.Hunks[1].End != 3 || d.Hunks[1].Summary != "feat: add a" {
		t.Fatalf("unexpected hunks: %+v", d.Hunks)
	}
}

func TestStatusCountsStayExactWhenGitOutputIsLongerThanTheCap(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	for i := 0; i < 600; i++ {
		write(t, dir, fmt.Sprintf("untracked-file-with-a-rather-long-name-%04d.txt", i), "x")
	}
	r := ok(t, smallResponses(t, dir), "git_get_status", args{"max_files": 3})
	var st struct {
		Untracked []any
		Counts    map[string]int
		Truncated bool
	}
	r.DataInto(t, &st)
	if st.Counts["untracked"] != 600 || len(st.Untracked) != 3 || !st.Truncated {
		t.Fatalf("want exact counts and a capped list: %+v", st)
	}
}

func TestDiffThatCannotBeReadWholeIsReportedAndNeverClaimedComplete(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	for i := 0; i < 600; i++ {
		write(t, dir, fmt.Sprintf("untracked-file-with-a-rather-long-name-%04d.txt", i), "x")
	}
	git(t, dir, "add", "-A")
	r := smallResponses(t, dir).Call("git_get_diff", args{"scope": "staged"})
	wantCode(t, r, contract.LimitExceeded)
}

func TestListingTagsAndBranchesWithASmallLimitWorksInARepositoryWithManyRefs(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	var names []string
	for i := 0; i < 400; i++ {
		names = append(names, fmt.Sprintf("refs/tags/release-candidate-number-%04d", i), fmt.Sprintf("refs/heads/feature/a-long-branch-name-number-%04d", i))
	}
	makeRefs(t, dir, names...)
	c := smallResponses(t, dir)
	for tool, key := range map[string]string{"git_list_tags": "tags", "git_list_branches": "branches"} {
		r := ok(t, c, tool, args{"limit": 2})
		var m map[string]any
		r.DataInto(t, &m)
		if len(m[key].([]any)) != 2 || m["truncated"] != true {
			t.Errorf("%s: want 2 items and truncated: %s", tool, r.Data)
		}
	}
}
