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

func TestATimeoutBeforeTheRefUpdateSaysNoCommitWasCreated(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	hook(t, dir, "pre-commit", "sleep 30\n")
	write(t, dir, "x.txt", "x\n")
	r := shortTimeout(t, dir, time.Second).Call("git_create_commit", args{"message": "feat: x", "paths": []string{"x.txt"}})
	wantCode(t, r, contract.OperationTimeout)
	if !strings.Contains(r.Errors[0].Message, "was not made") {
		t.Fatalf("message = %q", r.Errors[0].Message)
	}
	if got := git(t, dir, "status", "--short"); got != "?? x.txt" {
		t.Fatalf("status = %q, want only the untracked x.txt (no leftover intent-to-add entry)", got)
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
