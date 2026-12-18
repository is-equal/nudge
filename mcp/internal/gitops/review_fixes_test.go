package gitops_test

import (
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
	if time.Since(start) > 10*time.Second {
		t.Fatalf("the call took %s", time.Since(start))
	}
	if fileExists(filepath.Join(dir, ".git", "index.lock")) {
		t.Fatal("a stale index.lock was left")
	}
	if got := git(t, dir, "diff", "--cached", "--name-only"); got != "" {
		t.Fatalf("staged after the timeout = %q, want nothing", got)
	}
	// The next write works at once.
	ok(t, c, "git_stage_files", args{"paths": []string{"x.txt"}})
}

func TestAPlainCommitThatTimesOutLeavesNoLock(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	write(t, dir, ".git/hooks/pre-commit", "#!/bin/sh\nsleep 30\n")
	chmodExec(t, filepath.Join(dir, ".git/hooks/pre-commit"))
	write(t, dir, "x.txt", "x\n")
	git(t, dir, "add", "x.txt")
	cfg := mcptest.Config("git-mcp", dir)
	cfg.Timeout = time.Second
	c := connectWith(t, cfg, gitops.Options{WriteTimeout: time.Second})
	wantCode(t, c.Call("git_create_commit", args{"message": "feat: x"}), contract.OperationTimeout)
	if fileExists(filepath.Join(dir, ".git", "index.lock")) {
		t.Fatal("a stale index.lock was left")
	}
	ok(t, c, "git_unstage_files", args{"paths": []string{"x.txt"}})
}

func TestMergePreviewWorksWhenTheRepositoryPathHasColonAndSpaces(t *testing.T) {
	t.Parallel()
	base := realPath(t, t.TempDir())
	dir := filepath.Join(base, "my:proj with space")
	git(t, base, "init", "-q", "-b", "main", dir)
	commitFile(t, dir, "a.txt", "a\n", "init")
	git(t, dir, "checkout", "-q", "-b", "side")
	commitFile(t, dir, "b.txt", "b\n", "side")
	git(t, dir, "checkout", "-q", "main")
	commitFile(t, dir, "c.txt", "c\n", "main")
	r := ok(t, connect(t, dir), "git_preview_merge", args{"source": "side"})
	if field[bool](t, r, "can_fast_forward") {
		t.Fatal("diverged branches cannot fast-forward")
	}
}

func TestPoppingAStashDropsTheStashThatWasAppliedEvenIfAnotherWasPushedAfterTheLookup(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	c := connect(t, dir)
	write(t, dir, "a.txt", "first\n")
	git(t, dir, "stash", "push", "-q", "-m", "first")
	write(t, dir, "a.txt", "second\n")
	git(t, dir, "stash", "push", "-q", "-m", "second")
	// stash@{1} is "first". Pop it: "second" must remain.
	ok(t, c, "git_apply_stash", args{"stash": "stash@{1}", "pop": true})
	list := git(t, dir, "stash", "list")
	if strings.Contains(list, "first") || !strings.Contains(list, "second") {
		t.Fatalf("stash list after the pop:\n%s", list)
	}
	if got := git(t, dir, "show", "HEAD:a.txt"); got != "one\ntwo\nthree" {
		t.Fatalf("HEAD changed: %q", got)
	}
}
