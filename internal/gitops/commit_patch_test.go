package gitops_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/is-equal/nudge/internal/contract"
	"github.com/is-equal/nudge/internal/mcptest"
)

const twentyLines = "1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n11\n12\n13\n14\n15\n16\n17\n18\n19\n20\n"

func twentyRepo(t *testing.T) string {
	t.Helper()
	dir := newRepo(t)
	commitFile(t, dir, "f.txt", twentyLines, "feat: f")
	return dir
}

// edited replaces whole lines of twentyLines.
func edited(from ...string) string {
	for i := range from {
		from[i] = "\n" + from[i]
	}
	return strings.NewReplacer(from...).Replace(twentyLines)
}

// hunks returns the uncommitted patch of the server with only the hunks that hold one of the texts.
func hunks(t *testing.T, c *mcptest.Client, keep ...string) string {
	t.Helper()
	r := ok(t, c, "git_get_diff", args{"scope": "all_uncommitted", "detail": "patch"})
	var out strings.Builder
	for _, file := range strings.SplitAfter(field[string](t, r, "patch"), "\ndiff --git") {
		parts := strings.Split("\n"+strings.TrimSuffix(file, "diff --git"), "\n@@")
		var kept string
		for _, h := range parts[1:] {
			for _, k := range keep {
				if strings.Contains(h, k) {
					kept += "\n@@" + h
				}
			}
		}
		if kept != "" {
			head := strings.TrimPrefix(parts[0], "\n")
			if !strings.HasPrefix(head, "diff --git") {
				head = "diff --git" + head
			}
			out.WriteString(strings.TrimSuffix(head+kept, "\n") + "\n")
		}
	}
	return out.String()
}

func show(t *testing.T, dir, what string) string {
	t.Helper()
	out, err := exec.Command("git", "-C", dir, "show", what).Output()
	if err != nil {
		t.Fatalf("git show %s: %v", what, err)
	}
	return string(out)
}

func eq(t *testing.T, what, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("%s\n got: %q\nwant: %q", what, got, want)
	}
}

func TestTwoAgentsCommitTheirOwnHunksOfOneFile(t *testing.T) {
	t.Parallel()
	dir := twentyRepo(t)
	both := edited("2\n", "two\n", "19\n", "nineteen\n")
	write(t, dir, "f.txt", both)
	a, b := connect(t, dir), connect(t, dir)
	pa, pb := hunks(t, a, "+two"), hunks(t, b, "+nineteen")

	r := ok(t, a, "git_create_commit", args{"message": "feat: a", "patch": pa})
	eq(t, "commit a", show(t, dir, "HEAD:f.txt"), edited("2\n", "two\n"))
	eq(t, "the file on disk", readFile(t, filepath.Join(dir, "f.txt")), both)
	eq(t, "staged after a", git(t, dir, "diff", "--cached"), "")
	eq(t, "status after a", git(t, dir, "status", "--short"), "M f.txt")
	if p := field[[]any](t, r, "paths"); len(p) != 1 || p[0] != "f.txt" {
		t.Errorf("paths = %v", p)
	}

	ok(t, b, "git_create_commit", args{"message": "feat: b", "patch": pb})
	eq(t, "commit b", show(t, dir, "HEAD:f.txt"), both)
	eq(t, "status after b", git(t, dir, "status", "--short"), "")
}

func TestAPatchCommitsNewDeletedRenamedAndCRLFFiles(t *testing.T) {
	t.Parallel()
	dir := newRepo(t)
	write(t, dir, "gone.txt", "g\n")
	write(t, dir, "old name.txt", twentyLines)
	write(t, dir, "win.txt", "a\r\nb\r\nc\r\n")
	write(t, dir, "run.sh", "x\n")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "seed")
	if err := os.Remove(filepath.Join(dir, "gone.txt")); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "mv", "old name.txt", "ã new.txt")
	write(t, dir, "win.txt", "a\r\nB\r\nc\r\n")
	write(t, dir, "d/new.txt", "n") // no newline at the end
	chmodExec(t, filepath.Join(dir, "run.sh"))
	git(t, dir, "add", "-N", "d/new.txt")
	patch := git(t, dir, "diff", "HEAD", "-M") + "\n"
	git(t, dir, "reset", "-q")
	c := connect(t, dir)
	ok(t, c, "git_create_commit", args{"message": "feat: all", "patch": patch})
	eq(t, "status", git(t, dir, "status", "--short"), "")
	eq(t, "staged", git(t, dir, "diff", "--cached", "--raw"), "")
	eq(t, "win.txt", show(t, dir, "HEAD:win.txt"), "a\r\nB\r\nc\r\n")
	eq(t, "tree", git(t, dir, "-c", "core.quotePath=false", "ls-tree", "-r", "--format=%(objectmode) %(path)", "HEAD"),
		"100644 d/new.txt\n100755 run.sh\n100644 win.txt\n100644 ã new.txt")
}

func TestAPatchKeepsWhatIsStaged(t *testing.T) {
	t.Parallel()
	mine, theirs := edited("2\n", "two\n"), edited("19\n", "nineteen\n")
	for _, c := range []struct {
		name          string
		index, disk   string
		staged, after string // the staged version after the commit
	}{
		{"another change of the file is staged", theirs, edited("2\n", "two\n", "19\n", "nineteen\n"), "", edited("2\n", "two\n", "19\n", "nineteen\n")},
		{"the patch is staged", mine, mine, "", mine},
		{"the patch and another change are staged", edited("2\n", "two\n", "19\n", "nineteen\n"), edited("2\n", "two\n", "19\n", "nineteen\n"), "", edited("2\n", "two\n", "19\n", "nineteen\n")},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir := twentyRepo(t)
			write(t, dir, "f.txt", c.index)
			write(t, dir, "other.txt", "o\n")
			git(t, dir, "add", ".")
			write(t, dir, "f.txt", c.disk)
			cl := connect(t, dir)
			ok(t, cl, "git_create_commit", args{"message": "feat: mine", "patch": hunks(t, cl, "+two")})
			eq(t, "commit", show(t, dir, "HEAD:f.txt"), mine)
			eq(t, "index", show(t, dir, ":f.txt"), c.after)
			eq(t, "disk", readFile(t, filepath.Join(dir, "f.txt")), c.disk)
			eq(t, "the other staged file", git(t, dir, "diff", "--cached", "--name-only", "--diff-filter=A"), "other.txt")
			eq(t, "files of the commit", git(t, dir, "show", "--name-only", "--format=", "HEAD"), "f.txt")
		})
	}
}

// The same line can stand in several places, so "the patch is in the staging area already" is
// judged by place and not by text.
func TestAPatchIsNotTakenAsStagedWhenTheSameTextIsStagedElsewhere(t *testing.T) {
	t.Parallel()
	dir := newRepo(t)
	block := "a\nb\nc\nd\ne\nf\n"
	x := "a\nb\nc\nX\nd\ne\nf\n"
	commitFile(t, dir, "f.txt", block+block+block, "feat: f")
	write(t, dir, "f.txt", block+block+x)
	git(t, dir, "add", ".")
	write(t, dir, "f.txt", x+block+x)
	patch := "--- a/f.txt\n+++ b/f.txt\n@@ -1,6 +1,7 @@\n a\n b\n c\n+X\n d\n e\n f\n"
	ok(t, connect(t, dir), "git_create_commit", args{"message": "feat: x", "patch": patch})
	eq(t, "commit", show(t, dir, "HEAD:f.txt"), x+block+block)
	eq(t, "index", show(t, dir, ":f.txt"), x+block+x)
}

func unchanged(t *testing.T, dir string, do func()) {
	t.Helper()
	state := func() string {
		return git(t, dir, "rev-parse", "HEAD") + git(t, dir, "ls-files", "--stage") + git(t, dir, "status", "--porcelain") + git(t, dir, "diff")
	}
	before := state()
	do()
	eq(t, "the repository after a refused call", state(), before)
}

func TestAPatchThatCannotBeCommittedChangesNothing(t *testing.T) {
	t.Parallel()
	dir := twentyRepo(t)
	write(t, dir, "f.txt", edited("2\n", "TWO\n"))
	git(t, dir, "add", ".")
	write(t, dir, "f.txt", edited("2\n", "two\n"))
	c := connect(t, dir)
	good := hunks(t, c, "+two")
	call := func(code contract.Code, a args) {
		t.Helper()
		unchanged(t, dir, func() {
			a["message"] = "feat: x"
			wantCode(t, c.Call("git_create_commit", a), code)
		})
	}
	call(contract.InvalidState, args{"patch": good}) // another version of the line is staged
	git(t, dir, "reset", "-q")
	call(contract.ContentMismatch, args{"patch": strings.Replace(good, " 3\n", " three\n", 1)})
	call(contract.InvalidArgument, args{"patch": "not a patch"})
	call(contract.InvalidArgument, args{"patch": good, "paths": []string{"f.txt"}})
	call(contract.ConcurrentModification, args{"patch": good, "expected_head": strings.Repeat("a", 40)})
	call(contract.ContentMismatch, args{"patch": "--- /dev/null\n+++ b/../out.txt\n@@ -0,0 +1 @@\n+x\n"})
	call(contract.ContentMismatch, args{"patch": "--- /dev/null\n+++ b/.git/hooks/pre-commit\n@@ -0,0 +1 @@\n+x\n"})
	hook(t, dir, "pre-commit", "echo no way >&2; exit 1\n")
	call(contract.GitCommandFailed, args{"patch": good})
	if err := os.Remove(filepath.Join(dir, ".git/hooks/pre-commit")); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "stash", "-q")
	conflictingBranches(t, dir)
	merge := exec.Command("git", "-C", dir, "merge", "other")
	if merge.Run() == nil {
		t.Fatal("want a conflict")
	}
	call(contract.InvalidState, args{"patch": good})
}

func TestTheHooksOfAPatchCommitSeeOnlyThePatchAndMayAddToIt(t *testing.T) {
	t.Parallel()
	dir := twentyRepo(t)
	write(t, dir, "f.txt", edited("2\n", "two\n", "19\n", "nineteen\n"))
	hook(t, dir, "pre-commit", "git diff --cached > seen.log\necho made > made.txt\ngit add made.txt\n")
	c := connect(t, dir)
	ok(t, c, "git_create_commit", args{"message": "feat: x", "patch": hunks(t, c, "+two")})
	seen := readFile(t, filepath.Join(dir, "seen.log"))
	if !strings.Contains(seen, "+two") || strings.Contains(seen, "nineteen") {
		t.Errorf("the hook must see the patch only: %s", seen)
	}
	eq(t, "files", git(t, dir, "show", "--name-only", "--format=", "HEAD"), "f.txt\nmade.txt")
	eq(t, "staged", git(t, dir, "diff", "--cached", "--name-only"), "")
}

func TestAPatchMakesTheFirstCommit(t *testing.T) {
	t.Parallel()
	dir := newRepo(t)
	write(t, dir, "a.txt", "one\ntwo\n")
	write(t, dir, "b.txt", "b\n")
	git(t, dir, "add", "b.txt")
	ok(t, connect(t, dir), "git_create_commit", args{"message": "feat: first", "patch": "--- /dev/null\n+++ b/a.txt\n@@ -0,0 +1 @@\n+one\n"})
	eq(t, "commit", show(t, dir, "HEAD:a.txt"), "one\n")
	eq(t, "status", git(t, dir, "status", "--short"), "M a.txt\nA  b.txt")
}

func TestAPatchWorksInALinkedWorktreeAndInASubmodule(t *testing.T) {
	t.Parallel()
	dir, lib := twentyRepo(t), twentyRepo(t)
	subAdd(t, dir, lib, "lib")
	before := git(t, dir, "rev-parse", "HEAD")
	git(t, dir, "worktree", "add", "-q", "-b", "wt", filepath.Join(dir, "wt"))
	for _, sub := range []string{"wt", "lib"} {
		at := filepath.Join(dir, sub)
		write(t, at, "f.txt", edited("2\n", "two\n", "19\n", "nineteen\n"))
		c := connect(t, at)
		patch := hunks(t, c, "+two")
		ok(t, connect(t, dir), "git_create_commit", args{"repo": sub, "message": "feat: in " + sub, "patch": patch})
		eq(t, sub, show(t, at, "HEAD:f.txt"), edited("2\n", "two\n"))
		eq(t, sub+" staged", git(t, at, "diff", "--cached"), "")
	}
	eq(t, "the HEAD of the main work tree", git(t, dir, "rev-parse", "HEAD"), before)
}

func TestAPatchOfTheServerAppliesWhateverTheUserConfigSays(t *testing.T) {
	t.Parallel()
	dir := newRepo(t)
	commitFile(t, dir, "src/f.txt", twentyLines, "feat: f")
	for _, kv := range [][2]string{{"diff.noprefix", "true"}, {"apply.whitespace", "error"}, {"apply.ignoreWhitespace", "change"}, {"core.splitIndex", "true"},
		{"core.untrackedCache", "true"}, {"color.ui", "always"}, {"diff.external", "/bin/false"}, {"merge.conflictStyle", "zdiff3"}} {
		git(t, dir, "config", kv[0], kv[1])
	}
	git(t, dir, "update-index", "--split-index")
	want := edited("2\n", "two  \n")
	write(t, dir, "src/f.txt", want)
	c := connect(t, dir)
	r := ok(t, c, "git_get_diff", args{"scope": "all_uncommitted", "detail": "patch"})
	ok(t, c, "git_create_commit", args{"message": "feat: x", "patch": field[string](t, r, "patch")})
	eq(t, "commit", show(t, dir, "HEAD:src/f.txt"), want)
	eq(t, "status", git(t, dir, "status", "--short"), "")
}

// This test must not run in parallel: wrapGit changes PATH.
func TestAPatchCommitThatRacesWithAnOutsideCommitIsUndone(t *testing.T) {
	dir := twentyRepo(t)
	write(t, dir, "f.txt", edited("2\n", "two\n"))
	c := connect(t, dir)
	patch := hunks(t, c, "+two")
	wrapGit(t, `[ "$1" = commit ]`, "unset GIT_INDEX_FILE; cd "+dir+" && echo o > other.txt && $REAL add other.txt && $REAL commit -q -m outside")
	wantCode(t, c.Call("git_create_commit", args{"message": "feat: x", "patch": patch}), contract.ConcurrentModification)
	eq(t, "HEAD", git(t, dir, "log", "-1", "--format=%s"), "outside")
	eq(t, "status", git(t, dir, "status", "--short"), "M f.txt")
	ok(t, c, "git_create_commit", args{"message": "feat: x", "patch": patch})
	eq(t, "files", git(t, dir, "ls-tree", "--name-only", "HEAD"), "f.txt\nother.txt")
}

func TestAPatchCommitThatTimesOutLeavesTheIndexRight(t *testing.T) {
	t.Parallel()
	for name, made := range map[string]bool{"pre-commit": false, "post-commit": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := twentyRepo(t)
			write(t, dir, "f.txt", edited("2\n", "two\n"))
			patch := hunks(t, connect(t, dir), "+two")
			hook(t, dir, name, "sleep 30\n")
			r := shortTimeout(t, dir, 3*time.Second).Call("git_create_commit", args{"message": "feat: x", "patch": patch})
			wantCode(t, r, contract.OperationTimeout)
			if got := field[bool](t, r, "commit_created"); got != made {
				t.Fatalf("commit_created = %v", got)
			}
			eq(t, "staged", git(t, dir, "diff", "--cached"), "")
			eq(t, "status", git(t, dir, "status", "--short"), map[bool]string{true: "", false: "M f.txt"}[made])
		})
	}
}
