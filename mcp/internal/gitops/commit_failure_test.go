package gitops_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/is-equal/nudge/mcp/internal/contract"
	"github.com/is-equal/nudge/mcp/internal/gitops"
	"github.com/is-equal/nudge/mcp/internal/mcptest"
)

func TestACommitThatTimesOutLeavesNoLockAndNothingStaged(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	write(t, dir, ".git/hooks/pre-commit", "#!/bin/sh\nsleep 30\n")
	chmodExec(t, filepath.Join(dir, ".git/hooks/pre-commit"))
	write(t, dir, "x.txt", "x\n")
	cfg := mcptest.Config("git-mcp", dir)
	cfg.Timeout = time.Second
	c := connectWith(t, cfg, gitops.Options{WriteTimeout: time.Second})
	start := time.Now()
	r := c.Call("git_create_commit", args{"message": "feat: x", "paths": []string{"x.txt"}})
	wantCode(t, r, contract.OperationTimeout)
	if !strings.Contains(r.Errors[0].Message, "was not made") {
		t.Fatalf("message = %q", r.Errors[0].Message)
	}
	if time.Since(start) > 10*time.Second {
		t.Fatalf("the call took %s", time.Since(start))
	}
	if fileExists(filepath.Join(dir, ".git", "index.lock")) {
		t.Fatal("a stale index.lock was left")
	}
	if got := git(t, dir, "status", "--short"); got != "?? x.txt" {
		t.Fatalf("status = %q, want only the untracked x.txt (nothing staged, no leftover intent-to-add entry)", got)
	}
	// The next write works at once.
	ok(t, c, "git_stage_files", args{"paths": []string{"x.txt"}})
}

func TestAFailedCommitWithADeletedPathLeavesTheDeletionUnstaged(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	hook(t, dir, "pre-commit", "exit 1\n")
	if err := os.Remove(filepath.Join(dir, "a.txt")); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "new.txt", "n\n")
	before := git(t, dir, "ls-files", "--stage")
	wantCode(t, connect(t, dir).Call("git_create_commit", args{"message": "feat: x", "paths": []string{"a.txt", "new.txt"}}), contract.GitCommandFailed)
	if after := git(t, dir, "ls-files", "--stage"); after != before {
		t.Fatalf("index changed:\nbefore %s\nafter  %s", before, after)
	}
	if got := git(t, dir, "status", "--short"); got != "D a.txt\n?? new.txt" && got != " D a.txt\n?? new.txt" {
		t.Fatalf("status = %q", got)
	}
}

func TestATimeoutReportsUnknownWhenAnotherProcessMovedHead(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	marker := filepath.Join(t.TempDir(), "in-hook")
	hook(t, dir, "pre-commit", "touch "+marker+"\nsleep 30\n")
	write(t, dir, "x.txt", "x\n")
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 200 && !fileExists(marker); i++ {
			time.Sleep(10 * time.Millisecond)
		}
		tree := git(t, dir, "rev-parse", "HEAD^{tree}")
		c := git(t, dir, "commit-tree", tree, "-p", "HEAD", "-m", "person")
		git(t, dir, "update-ref", "HEAD", c)
	}()
	r := shortTimeout(t, dir, time.Second).Call("git_create_commit", args{"message": "feat: x", "paths": []string{"x.txt"}})
	<-done
	wantCode(t, r, contract.OperationTimeout)
	var d struct {
		CommitCreated any    `json:"commit_created"`
		SHA           string `json:"sha"`
	}
	if err := json.Unmarshal(r.Data, &d); err != nil {
		t.Fatal(err)
	}
	head := git(t, dir, "rev-parse", "HEAD")
	if d.CommitCreated != "unknown" || d.SHA != head || !strings.Contains(r.Errors[0].Message, "git_get_log") {
		t.Fatalf("data = %s, message = %q", r.Data, r.Errors[0].Message)
	}
	if strings.Contains(git(t, dir, "ls-tree", "--name-only", "HEAD"), "x.txt") {
		t.Fatal("x.txt was never committed")
	}
}

func TestAnAmendThatTimesOutAfterTheRefUpdateReportsTheAmend(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	old := git(t, dir, "rev-parse", "HEAD")
	hook(t, dir, "post-commit", "sleep 5\n")
	r := shortTimeout(t, dir, 1500*time.Millisecond).Call("git_amend_commit", args{"message": "feat: amended", "expected_head": old})
	wantCode(t, r, contract.OperationTimeout)
	head := git(t, dir, "rev-parse", "HEAD")
	if head == old {
		t.Fatal("the amend must exist: the hook runs after the ref update")
	}
	var d struct {
		Amended any    `json:"amended"`
		SHA     string `json:"sha"`
	}
	if err := json.Unmarshal(r.Data, &d); err != nil || d.Amended != true || d.SHA != head || !strings.Contains(r.Errors[0].Message, head) {
		t.Fatalf("data = %s, message = %q", r.Data, r.Errors[0].Message)
	}
}

func TestTheCleanupAlsoRemovesTheIntentToAddOfAFileRemovedDuringTheCommit(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	hook(t, dir, "pre-commit", "rm -f x.txt\nexit 1\n")
	write(t, dir, "x.txt", "x\n")
	wantCode(t, connect(t, dir).Call("git_create_commit", args{"message": "feat: x", "paths": []string{"x.txt"}}), contract.GitCommandFailed)
	if got := git(t, dir, "ls-files", "--stage"); strings.Contains(got, "x.txt") {
		t.Fatalf("leftover index entry %q", got)
	}
}

func TestTheCleanupKeepsAnIntentToAddThatThePersonHadBeforeTheCall(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	hook(t, dir, "pre-commit", "exit 1\n")
	write(t, dir, "mine.txt", "m\n")
	git(t, dir, "add", "-N", "mine.txt")
	write(t, dir, "x.txt", "x\n")
	wantCode(t, connect(t, dir).Call("git_create_commit", args{"message": "feat: x", "paths": []string{"mine.txt", "x.txt"}}), contract.GitCommandFailed)
	if got := git(t, dir, "ls-files", "--stage"); !strings.Contains(got, "mine.txt") || strings.Contains(got, "x.txt") {
		t.Fatalf("index = %q, want the person's mine.txt kept and x.txt gone", got)
	}
}

// Known limit, documented in docs/git-mcp.md: git has no single command that removes an
// intent-to-add entry only if it still is one, so the cleanup reads the entries and removes them
// with a second command. A git add in that window is lost. The window is two git processes long.
func TestTheCleanupRemovesContentThePersonStagedBetweenItsTwoCommands(t *testing.T) {
	t.Skip("known limit: git offers no atomic remove-if-still-intent-to-add; see docs/git-mcp.md")
	dir := seededRepo(t)
	hook(t, dir, "pre-commit", "exit 1\n")
	write(t, dir, "x.txt", "agent\n")
	wrapGit(t, `[ "$1" = update-index ]`, `unset GIT_INDEX_FILE GIT_CONFIG_COUNT; cd `+dir+` && echo person > x.txt && $REAL add x.txt`)
	wantCode(t, connect(t, dir).Call("git_create_commit", args{"message": "feat: x", "paths": []string{"x.txt"}}), contract.GitCommandFailed)
	if got := git(t, dir, "ls-files", "--stage", "x.txt"); got == "" {
		t.Fatal("the person's staged x.txt was removed by the cleanup")
	}
}
