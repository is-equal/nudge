package gitops_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/is-equal/nudge/mcp/internal/contract"
	"github.com/is-equal/nudge/mcp/internal/gitops"
	"github.com/is-equal/nudge/mcp/internal/mcptest"
)

func hook(t *testing.T, dir, name, body string) {
	t.Helper()
	write(t, dir, ".git/hooks/"+name, "#!/bin/sh\n"+body)
	chmodExec(t, filepath.Join(dir, ".git", "hooks", name))
}

func shortTimeout(t *testing.T, dir string, d time.Duration) *mcptest.Client {
	t.Helper()
	cfg := mcptest.Config("git-mcp", dir)
	cfg.Timeout = d
	return connectWith(t, cfg, gitops.Options{WriteTimeout: d, NetworkTimeout: d})
}

// wrapGit puts a git on PATH that runs action once, when trigger holds, before the real git.
// Tests that use it must not run in parallel, because PATH is process-wide.
func wrapGit(t *testing.T, trigger, action string) string {
	t.Helper()
	real, _ := exec.LookPath("git")
	bin := t.TempDir()
	marker := filepath.Join(bin, "fired")
	script := "#!/bin/sh\nREAL=" + real + "\nif " + trigger + " && [ ! -e " + marker + " ]; then touch " + marker + "; ( " + action + " ); fi\nexec $REAL \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return marker
}

// twin copies a repository, so the same change can be committed with plain git.
func twin(t *testing.T, dir string) string {
	t.Helper()
	dst := realPath(t, t.TempDir())
	if out, err := exec.Command("cp", "-Rp", dir+"/.", dst).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	return dst
}

// sameAsCommitOnly commits paths through the server in dir and with plain git commit --only in
// its twin, then compares the commit, the staging area and the status.
func sameAsCommitOnly(t *testing.T, dir string, paths ...string) {
	t.Helper()
	other := twin(t, dir)
	untracked := git(t, other, append([]string{"ls-files", "-o", "--exclude-standard", "--"}, paths...)...)
	if untracked != "" {
		git(t, other, append([]string{"add", "-N", "--"}, strings.Fields(untracked)...)...)
	}
	ok(t, connect(t, dir), "git_create_commit", args{"message": "feat: same", "paths": paths})
	git(t, other, append([]string{"commit", "-q", "-m", "feat: same", "--only", "--"}, paths...)...)
	for _, q := range [][]string{{"show", "--raw", "--format=", "HEAD"}, {"diff", "--cached", "--raw"}, {"status", "--short"}, {"ls-files", "--stage"}} {
		if a, b := git(t, dir, q...), git(t, other, q...); a != b {
			t.Errorf("%v differs from git commit --only\n server: %q\n git:    %q", q, a, b)
		}
	}
}

func TestCommitWithPathsEqualsGitCommitOnlyForEveryKindOfChange(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	write(t, dir, "keep.txt", "k\n")
	write(t, dir, "gone.txt", "g\n")
	write(t, dir, "old-name.txt", "renamed content that is long enough to be detected as a rename\n")
	write(t, dir, "run.sh", "#!/bin/sh\n")
	write(t, dir, "d/deep/f.txt", "f\n")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "seed")
	// modified, deleted, renamed, mode change, new in a subfolder, and a change that stays out
	write(t, dir, "a.txt", "modified\n")
	if err := os.Remove(filepath.Join(dir, "gone.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(dir, "old-name.txt"), filepath.Join(dir, "new-name.txt")); err != nil {
		t.Fatal(err)
	}
	chmodExec(t, filepath.Join(dir, "run.sh"))
	write(t, dir, "d/deep/new.txt", "n\n")
	write(t, dir, "keep.txt", "left out\n")
	git(t, dir, "add", "keep.txt")
	sameAsCommitOnly(t, dir, "a.txt", "gone.txt", "old-name.txt", "new-name.txt", "run.sh", "d")
}

func TestCommitWithPathsEqualsGitCommitOnlyForANewFileAndInAnEmptyRepository(t *testing.T) {
	t.Parallel()
	dir := newRepo(t)
	write(t, dir, "first.txt", "1\n")
	write(t, dir, "other.txt", "2\n")
	sameAsCommitOnly(t, dir, "first.txt")
}

func TestAHookThatStagesAnotherFileMatchesGitCommitOnly(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	write(t, dir, "fmt.txt", "old\n")
	git(t, dir, "add", "fmt.txt")
	git(t, dir, "commit", "-q", "-m", "seed")
	hook(t, dir, "pre-commit", "echo formatted > fmt.txt\ngit add fmt.txt\n")
	write(t, dir, "x.txt", "x\n")
	sameAsCommitOnly(t, dir, "x.txt")
}

func TestASparseCheckoutCommitOfAFolderKeepsFilesOutsideTheCone(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	write(t, dir, "in/x.txt", "x\n")
	write(t, dir, "out/y.txt", "y\n")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "seed")
	git(t, dir, "sparse-checkout", "set", "in")
	write(t, dir, "in/x.txt", "x2\n")
	sameAsCommitOnly(t, dir, ".")
	if got := git(t, dir, "ls-tree", "-r", "--name-only", "HEAD"); !strings.Contains(got, "out/y.txt") {
		t.Fatalf("files outside the cone were deleted: %q", got)
	}
}

func TestCommitWithPathsInALinkedWorktreeAndASubmoduleUsesTheirOwnIndex(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	wt := filepath.Join(realPath(t, t.TempDir()), "wt")
	git(t, dir, "worktree", "add", "-q", "-b", "side", wt)
	write(t, dir, "main-staged.txt", "m\n")
	git(t, dir, "add", "main-staged.txt")
	write(t, wt, "w.txt", "w\n")
	c := connect(t, dir, filepath.Dir(wt))
	ok(t, c, "git_create_commit", args{"repo": wt, "message": "feat: w", "paths": []string{"w.txt"}})
	if got := git(t, wt, "show", "--name-only", "--format=", "HEAD"); got != "w.txt" {
		t.Fatalf("worktree commit has %q", got)
	}
	if got := git(t, dir, "diff", "--cached", "--name-only"); got != "main-staged.txt" {
		t.Fatalf("the main worktree's staging changed: %q", got)
	}
	if got := git(t, wt, "status", "--short"); got != "" {
		t.Fatalf("worktree status = %q", got)
	}

	sub := seededRepo(t)
	super := seededRepo(t)
	subAdd(t, super, sub, "mod")
	mod := filepath.Join(super, "mod")
	write(t, mod, "s.txt", "s\n")
	sc := connect(t, super)
	ok(t, sc, "git_create_commit", args{"repo": "mod", "message": "feat: s", "paths": []string{"s.txt"}})
	if got := git(t, mod, "status", "--short"); got != "" {
		t.Fatalf("submodule status = %q", got)
	}
	ok(t, sc, "git_create_commit", args{"message": "chore: bump mod", "paths": []string{"mod"}})
	if got := git(t, super, "status", "--short"); got != "" {
		t.Fatalf("superproject status after the gitlink commit = %q", got)
	}
	if git(t, super, "rev-parse", "HEAD:mod") != git(t, mod, "rev-parse", "HEAD") {
		t.Fatal("the gitlink must point to the submodule's new commit")
	}
}

func TestACommitWithPathsKeepsAnotherCommitThatLandedBeforeGitStarted(t *testing.T) {
	dir := seededRepo(t)
	real, _ := exec.LookPath("git")
	other := filepath.Join(t.TempDir(), "other-index")
	marker := wrapGit(t, `( [ "$1" = commit ] || [ "$2" = commit ] )`, `unset GIT_INDEX_FILE GIT_CONFIG_COUNT
    export GIT_INDEX_FILE=`+other+`
    cd `+dir+`
    `+real+` read-tree HEAD
    blob=$(echo d | `+real+` hash-object -w --stdin)
    `+real+` update-index --add --cacheinfo 100644,$blob,d.txt
    tree=$(`+real+` write-tree)
    c=$(`+real+` commit-tree $tree -p HEAD -m "other tool: add d")
    `+real+` update-ref HEAD $c`)
	write(t, dir, "x.txt", "x\n")
	ok(t, connect(t, dir), "git_create_commit", args{"message": "feat: x", "paths": []string{"x.txt"}})
	if !fileExists(marker) {
		t.Fatal("the race did not fire")
	}
	if got := git(t, dir, "ls-tree", "-r", "--name-only", "HEAD"); !strings.Contains(got, "d.txt") || !strings.Contains(got, "x.txt") {
		t.Fatalf("HEAD has %q, want both d.txt and x.txt", got)
	}
	if got := git(t, dir, "log", "--format=%s", "-3"); got != "feat: x\nother tool: add d\nfeat: add a" {
		t.Fatalf("log = %q", got)
	}
}

// git commit --only reads the index before it takes index.lock, then writes what it read. Another
// process's commit that read the index before this call's git add --intent-to-add drops the new
// entry. The wrapper writes that older index (HEAD's, here) just before this call's commit runs.
func TestAnIntentToAddEntryThatAnotherCommitDroppedIsARetryableConcurrentModification(t *testing.T) {
	dir := seededRepo(t)
	marker := wrapGit(t, `( [ "$1" = commit ] || [ "$2" = commit ] )`, `unset GIT_INDEX_FILE GIT_CONFIG_COUNT; cd `+dir+` && $REAL read-tree HEAD`)
	write(t, dir, "x.txt", "x\n")
	c := connect(t, dir)
	r := c.Call("git_create_commit", args{"message": "feat: x", "paths": []string{"x.txt"}})
	if !fileExists(marker) {
		t.Fatal("the race did not fire")
	}
	wantCode(t, r, contract.ConcurrentModification)
	if !r.Errors[0].Retryable {
		t.Fatalf("want a retryable error, got %+v", r.Errors)
	}
	if got := git(t, dir, "status", "--porcelain"); got != "?? x.txt" {
		t.Fatalf("status = %q, want x.txt untracked as before the call", got)
	}
	ok(t, c, "git_create_commit", args{"message": "feat: x", "paths": []string{"x.txt"}})
	if got := git(t, dir, "ls-tree", "--name-only", "HEAD", "x.txt"); got != "x.txt" {
		t.Fatalf("the retry did not commit x.txt: %q", got)
	}
}

// A commit without paths commits the whole staging area, which every process shares. Another
// process that commits in between takes this call's staged file with it. The wrapper runs that
// commit just before the call's check of the staging area, then just before git commit.
func TestAnotherCommitThatTookTheStagedChangesIsAConcurrentModification(t *testing.T) {
	for name, when := range map[string]string{
		"before the check of the staging area": `case " $* " in *" diff --cached --quiet "*) true;; *) false;; esac`,
		"before git commit":                    `( [ "$1" = commit ] || [ "$2" = commit ] )`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := seededRepo(t)
			c := connect(t, dir)
			write(t, dir, "x.txt", "x\n")
			ok(t, c, "git_stage_files", args{"paths": []string{"x.txt"}})
			head := git(t, dir, "rev-parse", "HEAD")
			marker := wrapGit(t, when, `unset GIT_INDEX_FILE GIT_CONFIG_COUNT; cd `+dir+` && $REAL commit -q -m "other: takes x"`)
			r := c.Call("git_create_commit", args{"message": "feat: x", "expected_head": head})
			if !fileExists(marker) {
				t.Fatal("the race did not fire")
			}
			wantCode(t, r, contract.ConcurrentModification)
			if !r.Errors[0].Retryable {
				t.Fatalf("want a retryable error, got %+v", r.Errors)
			}
			if got := git(t, dir, "ls-tree", "--name-only", "HEAD", "x.txt"); got != "x.txt" {
				t.Fatalf("x.txt is not in the other commit: %q", got)
			}
		})
	}
}

func TestATimeoutAfterTheRefUpdateReportsTheCommitAndLeavesNoStagedRevert(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	hook(t, dir, "post-commit", "sleep 5\n")
	write(t, dir, "a.txt", "agent change\n")
	before := git(t, dir, "rev-parse", "HEAD")
	r := shortTimeout(t, dir, 1500*time.Millisecond).Call("git_create_commit", args{"message": "feat: agent", "paths": []string{"a.txt"}})
	wantCode(t, r, contract.OperationTimeout)
	head := git(t, dir, "rev-parse", "HEAD")
	if head == before {
		t.Fatal("the commit must exist: the hook runs after the ref update")
	}
	if got := git(t, dir, "diff", "--cached", "--name-only"); got != "" {
		t.Fatalf("staged after the timeout = %q, want nothing (a staged revert would undo the commit)", got)
	}
	if !strings.Contains(r.Errors[0].Message, head) {
		t.Fatalf("the message must name the commit %s: %q", head, r.Errors[0].Message)
	}
	var d struct {
		CommitCreated bool   `json:"commit_created"`
		SHA           string `json:"sha"`
	}
	if err := json.Unmarshal(r.Data, &d); err != nil || !d.CommitCreated || d.SHA != head {
		t.Fatalf("data = %s", r.Data)
	}
}

func TestEveryLockFailureIsRetryableAndNamesTheFileEvenWhenTheLockIsOld(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	write(t, dir, "x.txt", "x\n")
	lock := filepath.Join(dir, ".git", "index.lock")
	write(t, dir, ".git/index.lock", "")
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(lock, old, old); err != nil {
		t.Fatal(err)
	}
	for _, a := range []args{{"message": "feat: y", "paths": []string{"x.txt"}}} {
		r := connect(t, dir).Call("git_create_commit", a)
		wantCode(t, r, contract.ConcurrentModification)
		e := r.Errors[0]
		if !e.Retryable || !strings.Contains(e.Message, "index.lock") || !strings.Contains(e.Message, "no git process is running") || strings.Contains(e.Message, "never removes") {
			t.Fatalf("error = %+v", e)
		}
	}
	r := connect(t, dir).Call("git_stage_files", args{"paths": []string{"x.txt"}})
	wantCode(t, r, contract.ConcurrentModification)
	if !r.Errors[0].Retryable || !strings.Contains(r.Errors[0].Message, "no git process is running") {
		t.Fatalf("error = %+v", r.Errors[0])
	}
	if !fileExists(lock) {
		t.Fatal("the lock file must stay")
	}
}

// A pre-commit hook must run as in the terminal: git exports GIT_LITERAL_PATHSPECS to hooks when
// it is set, so the server must not set it. Without it the guard of '*.secret' works with paths.
func TestAHookThatGuardsAGlobBlocksACommitWithPathsToo(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	hook(t, dir, "pre-commit", `if git diff --cached --name-only -- '*.secret' | grep -q .; then echo "secret staged" >&2; exit 1; fi
`)
	write(t, dir, "k.secret", "token\n")
	c := connect(t, dir)
	ok(t, c, "git_stage_files", args{"paths": []string{"k.secret"}})
	wantCode(t, c.Call("git_create_commit", args{"message": "feat: k"}), contract.GitCommandFailed)
	ok(t, c, "git_unstage_files", args{"paths": []string{"k.secret"}})
	wantCode(t, c.Call("git_create_commit", args{"message": "feat: k", "paths": []string{"k.secret"}}), contract.GitCommandFailed)
	if strings.Contains(git(t, dir, "ls-tree", "--name-only", "HEAD"), "k.secret") {
		t.Fatal("the hook was bypassed")
	}
}

func TestAHookDoesNotSeeLiteralPathspecsInItsEnvironment(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	out := filepath.Join(t.TempDir(), "env")
	hook(t, dir, "pre-commit", "echo \"[$GIT_LITERAL_PATHSPECS]\" > "+out+"\n")
	write(t, dir, "x.txt", "x\n")
	ok(t, connect(t, dir), "git_create_commit", args{"message": "feat: x", "paths": []string{"x.txt"}})
	if got := strings.TrimSpace(readFile(t, out)); got != "[]" {
		t.Fatalf("hook saw GIT_LITERAL_PATHSPECS=%s", got)
	}
}

func TestPathspecMagicGlobsAndDashesAreLiteralInEveryToolThatTakesPaths(t *testing.T) {
	t.Parallel()
	for _, p := range []string{"*.txt", ":(top)b.txt", ":(glob)*.txt", "-b.txt", "--all", ":!a.txt"} {
		dir := seededRepo(t)
		write(t, dir, "b.txt", "b\n")
		write(t, dir, "a.txt", "changed\n")
		c := connect(t, dir)
		before := git(t, dir, "rev-parse", "HEAD")
		wantCode(t, c.Call("git_create_commit", args{"message": "feat: m", "paths": []string{p}}), contract.ResourceNotFound)
		if git(t, dir, "rev-parse", "HEAD") != before {
			t.Errorf("%q: the commit moved HEAD", p)
		}
		r := c.Call("git_stage_files", args{"paths": []string{p}})
		if r.Success || git(t, dir, "diff", "--cached", "--name-only") != "" {
			t.Errorf("%q: stage must fail and stage nothing", p)
		}
		r = c.Call("git_save_stash", args{"paths": []string{p}})
		if r.Success || git(t, dir, "stash", "list") != "" {
			t.Errorf("%q: stash must fail and stash nothing", p)
		}
	}
	// A file whose name has glob characters is matched literally, and alone.
	dir := seededRepo(t)
	write(t, dir, "*.txt", "star\n")
	write(t, dir, "b.txt", "b\n")
	ok(t, connect(t, dir), "git_create_commit", args{"message": "feat: star", "paths": []string{"*.txt"}})
	if got := git(t, dir, "show", "--name-only", "--format=", "HEAD"); got != "*.txt" {
		t.Fatalf("commit has %q, want only the file named *.txt", got)
	}
	// And "." still means the whole repository.
	ok(t, connect(t, dir), "git_create_commit", args{"message": "feat: rest", "paths": []string{"."}})
	if git(t, dir, "status", "--short") != "" {
		t.Fatal(". must commit everything")
	}
}

func TestACommitOfANewFolderLargerThanTheOutputCapCommitsEveryFile(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	for i := 0; i < 300; i++ {
		write(t, dir, "v/"+strings.Repeat("n", 58)+pad3(i), "x\n")
	}
	ok(t, smallResponses(t, dir), "git_create_commit", args{"message": "feat: v", "paths": []string{"v"}})
	if got := len(strings.Fields(git(t, dir, "ls-tree", "-r", "--name-only", "HEAD", "v"))); got != 300 {
		t.Fatalf("HEAD has %d of the 300 files", got)
	}
	if git(t, dir, "status", "--short") != "" {
		t.Fatal("nothing may be left")
	}
}

func pad3(i int) string { s := "00" + itoa(i); return s[len(s)-3:] }

func itoa(i int) string { b, _ := json.Marshal(i); return string(b) }

// A stale index write of an outside git process drops this call's intent-to-add entry of d/n.txt.
// When d/t.txt has a change, the commit lands without n.txt: the call succeeds and says so. When
// it has none, git finds nothing to commit, which is a concurrent modification.
func TestACommitThatLostANewFileToAnotherProcessSaysSo(t *testing.T) {
	for name, changed := range map[string]bool{"with another change": true, "without another change": false} {
		t.Run(name, func(t *testing.T) {
			dir := seededRepo(t)
			commitFile(t, dir, "d/t.txt", "one\n", "feat: t")
			if changed {
				write(t, dir, "d/t.txt", "two\n")
			}
			write(t, dir, "d/n.txt", "new\n")
			marker := wrapGit(t, `( [ "$1" = commit ] || [ "$2" = commit ] )`, `unset GIT_INDEX_FILE GIT_CONFIG_COUNT; cd `+dir+` && $REAL update-index --force-remove -- d/n.txt`)
			r := connect(t, dir).Call("git_create_commit", args{"message": "feat: d", "paths": []string{"d"}})
			if !fileExists(marker) {
				t.Fatal("the race did not fire")
			}
			if git(t, dir, "status", "--porcelain", "--", "d/n.txt") != "?? d/n.txt" {
				t.Fatal("d/n.txt is not untracked after the call")
			}
			if !changed {
				wantCode(t, r, contract.ConcurrentModification)
				return
			}
			if !r.Success {
				t.Fatalf("the commit landed, but the call failed: %+v", r.Errors)
			}
			if got := field[[]any](t, r, "not_committed"); len(got) != 1 || got[0] != "d/n.txt" {
				t.Fatalf("not_committed = %v, want [d/n.txt]", got)
			}
			if len(r.Warnings) == 0 || !strings.Contains(strings.Join(r.Warnings, " "), "d/n.txt") {
				t.Fatalf("no warning names d/n.txt: %v", r.Warnings)
			}
			if got := git(t, dir, "show", "HEAD:d/t.txt"); got != "two" {
				t.Fatalf("d/t.txt in HEAD = %q", got)
			}
		})
	}
}

// git lists an embedded repository as "sub/" and indexes it as "sub". A typo next to it is an
// unknown path, not a race, and the failed commit leaves sub untracked as before.
func TestAnEmbeddedRepositoryNextToAnUnknownPathIsNotARaceAndIsNotLeftStaged(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	sub := filepath.Join(dir, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, sub, "init", "-q")
	commitFile(t, sub, "s.txt", "s\n", "feat: s")
	wantCode(t, connect(t, dir).Call("git_create_commit", args{"message": "feat: sub", "paths": []string{"sub", "typo.txt"}}), contract.ResourceNotFound)
	if got := git(t, dir, "status", "--porcelain"); got != "?? sub/" {
		t.Fatalf("status = %q, want sub untracked as before", got)
	}
}

// Every commit writes the shared .git/COMMIT_EDITMSG, so a concurrent commit can leave it empty
// under this one, and git aborts. The commit-msg hook plays the other process: it empties the file
// and, in the race, moves HEAD.
func TestAnEmptyMessageAbortIsAConcurrentModificationOnlyWhenHeadMoved(t *testing.T) {
	for name, moves := range map[string]bool{"HEAD moved": true, "HEAD stayed": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := seededRepo(t)
			body := ": > \"$1\"\n"
			if moves {
				body += "unset GIT_INDEX_FILE\nc=$(git commit-tree HEAD^{tree} -p HEAD -m other) && git update-ref HEAD $c\n"
			}
			hook(t, dir, "commit-msg", body)
			write(t, dir, "x.txt", "x\n")
			c := connect(t, dir)
			ok(t, c, "git_stage_files", args{"paths": []string{"x.txt"}})
			r := c.Call("git_create_commit", args{"message": "feat: x"})
			if moves {
				wantCode(t, r, contract.ConcurrentModification)
				return
			}
			if r.Success || r.HasError(contract.ConcurrentModification) {
				t.Fatalf("want the commit's own error, got %+v", r)
			}
		})
	}
}

// commit.cleanup=strip empties a message of comment lines, and git aborts with "empty commit
// message". That is the message's fault, not a race, even when HEAD moved during the call.
func TestAMessageOfOnlyCommentsKeepsItsErrorEvenWhenHeadMoved(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	git(t, dir, "config", "commit.cleanup", "strip")
	hook(t, dir, "commit-msg", "unset GIT_INDEX_FILE\nc=$(git commit-tree HEAD^{tree} -p HEAD -m other) && git update-ref HEAD $c\n")
	write(t, dir, "x.txt", "x\n")
	c := connect(t, dir)
	ok(t, c, "git_stage_files", args{"paths": []string{"x.txt"}})
	r := c.Call("git_create_commit", args{"message": "# only a comment\n"})
	if r.Success || r.HasError(contract.ConcurrentModification) {
		t.Fatalf("want the message's own error, got %+v", r)
	}
}
