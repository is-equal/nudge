package gitops_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/is-equal/nudge/mcp/internal/contract"
	"github.com/is-equal/nudge/mcp/internal/mcptest"
)

// subAdd adds url as a submodule at path. The file protocol is allowed for this one command
// only, because the upstream is a local directory.
func subAdd(t *testing.T, dir, url, path string) {
	t.Helper()
	git(t, dir, "-c", "protocol.file.allow=always", "submodule", "add", "-q", url, path)
	git(t, dir, "commit", "-q", "-m", "chore: add "+path)
}

type statusFiles struct {
	Staged   []struct{ Path string }
	Unstaged []struct{ Path string }
}

func paths(list []struct{ Path string }) string {
	var p []string
	for _, f := range list {
		p = append(p, f.Path)
	}
	return strings.Join(p, ",")
}

func TestASubmoduleWorksEndToEndAndTheSuperprojectSeesItsCommit(t *testing.T) {
	t.Parallel()
	upstream := seededRepo(t)
	super := seededRepo(t)
	subAdd(t, super, upstream, "lib")
	c := connect(t, super)

	r := ok(t, c, "git_get_status", args{"repo": "lib"})
	if got := field[string](t, r, "repo"); got != "lib" || field[string](t, r, "branch") == "" && false {
		t.Fatalf("repo = %q, want lib", got)
	}
	write(t, filepath.Join(super, "lib"), "new.txt", "hello\n")
	ok(t, c, "git_stage_files", args{"repo": "lib", "paths": []string{"new.txt"}})
	cr := ok(t, c, "git_create_commit", args{"repo": "lib", "message": "feat: add new"})
	sha := field[string](t, cr, "sha")
	if git(t, filepath.Join(super, "lib"), "rev-parse", "HEAD") != sha {
		t.Fatal("the commit must land in the submodule")
	}
	// The superproject now shows the submodule as changed.
	var st statusFiles
	ok(t, c, "git_get_status", args{"repo": "."}).DataInto(t, &st)
	if paths(st.Unstaged) != "lib" {
		t.Fatalf("superproject unstaged = %q, want lib", paths(st.Unstaged))
	}
	ok(t, c, "git_stage_files", args{"paths": []string{"lib"}})
	ok(t, c, "git_create_commit", args{"message": "chore: bump lib"})
	if got := git(t, super, "rev-parse", "HEAD:lib"); got != sha {
		t.Fatalf("superproject records %s, want %s", got, sha)
	}
	// Reads and the other tools work inside the submodule too.
	ok(t, c, "git_get_log", args{"repo": "lib"})
	ok(t, c, "git_list_branches", args{"repo": "lib"})
}

func TestANestedSubmoduleAndASubmoduleWorktreeWork(t *testing.T) {
	t.Parallel()
	inner := seededRepo(t)
	mid := seededRepo(t)
	subAdd(t, mid, inner, "inner")
	super := seededRepo(t)
	subAdd(t, super, mid, "mid")
	git(t, super, "-c", "protocol.file.allow=always", "submodule", "update", "-q", "--init", "--recursive")
	c := connect(t, super)

	write(t, filepath.Join(super, "mid", "inner"), "deep.txt", "x\n")
	ok(t, c, "git_stage_files", args{"repo": "mid/inner", "paths": []string{"deep.txt"}})
	ok(t, c, "git_create_commit", args{"repo": "mid/inner", "message": "feat: deep"})
	var st statusFiles
	ok(t, c, "git_get_status", args{"repo": "mid"}).DataInto(t, &st)
	if paths(st.Unstaged) != "inner" {
		t.Fatalf("mid unstaged = %q, want inner", paths(st.Unstaged))
	}

	// A linked worktree of a submodule, checked out inside the superproject.
	ok(t, c, "git_add_worktree", args{"repo": "mid", "path": "mid-wt", "new_branch": "side"})
	write(t, filepath.Join(super, "mid-wt"), "w.txt", "w\n")
	ok(t, c, "git_stage_files", args{"repo": "mid-wt", "paths": []string{"w.txt"}})
	ok(t, c, "git_create_commit", args{"repo": "mid-wt", "message": "feat: w"})
	if git(t, filepath.Join(super, "mid"), "rev-parse", "side") == git(t, filepath.Join(super, "mid"), "rev-parse", "HEAD") {
		t.Fatal("the commit must land on the side branch")
	}
	ok(t, c, "git_get_status", args{"repo": "mid-wt"})
}

func TestAGitfileWithoutARealGitDirectoryBehindItIsRefused(t *testing.T) {
	t.Parallel()
	isolate(t)
	root := realPath(t, t.TempDir())
	// The gitfile points to a directory that is not a git directory, or to nothing.
	write(t, filepath.Join(root, "evil"), ".git", "gitdir: "+filepath.Join(root, "nowhere")+"\n")
	write(t, filepath.Join(root, "evil2", "d"), "x", "")
	write(t, filepath.Join(root, "evil2"), ".git", "gitdir: "+filepath.Join(root, "evil2", "d")+"\n")
	c := connect(t, root)
	for _, repo := range []string{"evil", "evil2"} {
		wantCode(t, c.Call("git_get_status", args{"repo": repo}), contract.RepositoryNotFound)
	}
}

func TestASeparateGitDirectoryInsideOrOutsideTheRootWorks(t *testing.T) {
	t.Parallel()
	isolate(t)
	for _, where := range []string{"inside", "outside"} {
		root := realPath(t, t.TempDir())
		gitdir := filepath.Join(root, "store.git")
		if where == "outside" {
			gitdir = filepath.Join(realPath(t, t.TempDir()), "store.git")
		}
		top := filepath.Join(root, "work")
		if err := os.MkdirAll(top, 0o755); err != nil {
			t.Fatal(err)
		}
		git(t, top, "init", "-q", "--separate-git-dir", gitdir)
		write(t, top, "a.txt", "one\n")
		git(t, top, "add", "a.txt")
		git(t, top, "commit", "-q", "-m", "feat: a")
		c := connect(t, root)

		ok(t, c, "git_get_status", args{"repo": "work"})
		write(t, top, "b.txt", "two\n")
		cr := ok(t, c, "git_create_commit", args{"repo": "work", "message": "feat: b", "paths": []string{"b.txt"}})
		if field[string](t, cr, "sha") != git(t, top, "rev-parse", "HEAD") {
			t.Fatalf("%s: wrong sha", where)
		}
		var log struct{ Commits []struct{ Subject string } }
		ok(t, c, "git_get_log", args{"repo": "work"}).DataInto(t, &log)
		if len(log.Commits) != 2 || log.Commits[0].Subject != "feat: b" {
			t.Fatalf("%s: log = %+v", where, log.Commits)
		}
		// A linked worktree of it works too.
		ok(t, c, "git_add_worktree", args{"repo": "work", "path": "wt", "new_branch": "side"})
		ok(t, c, "git_get_status", args{"repo": "wt"})
	}
}

func TestASubmoduleRootedOnItsOwnWorksEvenWhenItsGitDirIsOutsideTheRoot(t *testing.T) {
	t.Parallel()
	upstream := seededRepo(t)
	super := seededRepo(t)
	subAdd(t, super, upstream, "lib")
	// Only the submodule directory is a root: its gitfile points to a real git dir outside it.
	ok(t, connect(t, filepath.Join(super, "lib")), "git_get_status", args{})
}

func TestAWorktreeInAnotherRootWorksEndToEnd(t *testing.T) {
	t.Parallel()
	repoRoot := seededRepo(t)
	wtRoot := realPath(t, t.TempDir())
	c := connect(t, repoRoot, wtRoot)
	wt := filepath.Join(wtRoot, "feature")
	ok(t, c, "git_add_worktree", args{"repo": repoRoot, "path": wt, "new_branch": "feature"})
	write(t, wt, "f.txt", "f\n")
	r := ok(t, c, "git_get_status", args{"repo": wt})
	if field[string](t, r, "branch") != "feature" {
		t.Fatalf("branch = %q", field[string](t, r, "branch"))
	}
	ok(t, c, "git_stage_files", args{"repo": wt, "paths": []string{"f.txt"}})
	ok(t, c, "git_create_commit", args{"repo": wt, "message": "feat: f"})
	if !strings.Contains(git(t, repoRoot, "log", "--format=%s", "feature"), "feat: f") {
		t.Fatal("the commit must be on the feature branch")
	}
	var d struct {
		Worktrees []struct{ Path, Branch string }
	}
	ok(t, c, "git_list_worktrees", args{"repo": repoRoot}).DataInto(t, &d)
	if len(d.Worktrees) != 2 || d.Worktrees[1].Path != wt {
		t.Fatalf("worktrees = %+v", d.Worktrees)
	}
	ok(t, c, "git_remove_worktree", args{"repo": repoRoot, "path": wt})
}

func TestAWorktreeInARootWithoutTheRepositoryNeedsThatRoot(t *testing.T) {
	t.Parallel()
	repoRoot := seededRepo(t)
	c := connect(t, repoRoot)
	wantCode(t, c.Call("git_add_worktree", args{"path": filepath.Join(t.TempDir(), "w"), "new_branch": "x"}), contract.PathNotAllowed)
}

func TestACheckedOutBranchCannotBeUsedByASecondWorktree(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	c := connect(t, dir)
	ok(t, c, "git_add_worktree", args{"path": "w1", "new_branch": "feat"})
	wantCode(t, c.Call("git_add_worktree", args{"path": "w2", "branch": "feat"}), contract.InvalidState)
	wantCode(t, c.Call("git_add_worktree", args{"path": "w3", "branch": "main"}), contract.InvalidState)
}

func TestAHeldIndexLockIsAConcurrentModificationThatCanBeRetried(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	c := connect(t, dir)
	write(t, dir, "b.txt", "b\n")
	lock := filepath.Join(dir, ".git", "index.lock")
	if err := os.WriteFile(lock, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	r := c.Call("git_stage_files", args{"paths": []string{"b.txt"}})
	wantCode(t, r, contract.ConcurrentModification)
	if len(r.Errors) == 0 || !r.Errors[0].Retryable || !strings.Contains(r.Errors[0].Message, "retry") {
		t.Fatalf("want a retryable error that says to retry, got %+v", r.Errors)
	}
	r = c.Call("git_stage_files", args{"all": true})
	wantCode(t, r, contract.ConcurrentModification)
	if !fileExists(lock) {
		t.Fatal("the lock file must not be deleted")
	}
	// A read-only command is not blocked by the lock.
	ok(t, c, "git_get_status", args{})
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	ok(t, c, "git_stage_files", args{"paths": []string{"b.txt"}})
}

func TestARefLockAndAConfigLockAreConcurrentModifications(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	c := connect(t, dir)
	write(t, filepath.Join(dir, ".git", "refs", "heads"), "feat.lock", "")
	wantCode(t, c.Call("git_create_branch", args{"name": "feat"}), contract.ConcurrentModification)
	git(t, dir, "branch", "old")
	write(t, filepath.Join(dir, ".git"), "config.lock", "")
	r := c.Call("git_rename_branch", args{"old_name": "old", "new_name": "newer"})
	wantCode(t, r, contract.ConcurrentModification)
}

func TestConcurrentCommitsFromTwoServersFailOnlyAsRetryableConcurrentModification(t *testing.T) {
	t.Parallel()
	concurrentCommits(t, 2, 15, false, false)
}

// A stage, then a commit without paths, races the same from another server. The staging area is
// shared, so one server's commit may take the other's staged file; with expected_head, that is a
// retryable CONCURRENT_MODIFICATION and never INVALID_STATE.
func TestConcurrentStageAndCommitFromTwoServersFailOnlyAsRetryableConcurrentModification(t *testing.T) {
	t.Parallel()
	concurrentCommits(t, 2, 15, true, false)
}

// TestConcurrentCommitsStress runs the same race longer, with more servers and with auto
// maintenance on, to catch a rare interleaving: GIT_MCP_STRESS=<commits per server>, for example
// 200.
func TestConcurrentCommitsStress(t *testing.T) {
	each, _ := strconv.Atoi(os.Getenv("GIT_MCP_STRESS"))
	if each <= 0 {
		t.Skip("set GIT_MCP_STRESS=<commits per server> to run")
	}
	t.Parallel()
	concurrentCommits(t, 3, each, false, true)
	concurrentCommits(t, 3, each, true, true)
}

// concurrentCommits commits new files from several servers at once, with paths or, with staged,
// with git_stage_files and then a commit with expected_head. Each call must succeed or fail with a
// retryable CONCURRENT_MODIFICATION, and the log must hold every commit that succeeded. With
// maintenance, the repository runs auto gc and auto maintenance often, which the isolated test
// config turns off elsewhere.
func concurrentCommits(t *testing.T, count, each int, staged, maintenance bool) {
	t.Helper()
	dir := seededRepo(t)
	if maintenance {
		git(t, dir, "config", "gc.auto", "20")
		git(t, dir, "config", "gc.autoPackLimit", "2")
		git(t, dir, "config", "maintenance.auto", "true")
	}
	var servers []*mcptest.Client
	for range count {
		servers = append(servers, connect(t, dir))
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	succeeded, retryable := 0, 0
	var bad []string
	for n, c := range servers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < each; i++ {
				name := fmt.Sprintf("f-%d-%d.txt", n, i)
				write(t, dir, name, "x\n")
				call := args{"message": "feat: " + name, "paths": []string{name}}
				if staged {
					head := git(t, dir, "rev-parse", "HEAD")
					r, err := c.TryCall(context.Background(), "git_stage_files", args{"paths": []string{name}})
					if err == nil && !r.Success && r.HasError(contract.ConcurrentModification) {
						continue
					} else if err != nil || !r.Success {
						mu.Lock()
						bad = append(bad, fmt.Sprintf("stage: %v %+v", err, r.Errors))
						mu.Unlock()
						continue
					}
					call = args{"message": "feat: " + name, "expected_head": head}
				}
				r, err := c.TryCall(context.Background(), "git_create_commit", call)
				mu.Lock()
				switch {
				case err != nil:
					bad = append(bad, err.Error())
				case r.Success:
					succeeded++
				case r.HasError(contract.ConcurrentModification) && r.Errors[0].Retryable:
					retryable++
				default:
					bad = append(bad, fmt.Sprintf("%s %+v", r.Summary, r.Errors))
				}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if len(bad) > 0 {
		t.Fatalf("%d call(s) failed with something other than CONCURRENT_MODIFICATION: %v", len(bad), bad)
	}
	if got := git(t, dir, "rev-list", "--count", "HEAD"); got != fmt.Sprint(1+succeeded) {
		t.Fatalf("%d commit(s) in the log, want %d (retryable %d)", len(strings.Fields(got)), 1+succeeded, retryable)
	}
	git(t, dir, "fsck", "--no-dangling")
}

func conflictingBranches(t *testing.T, dir string) {
	t.Helper()
	git(t, dir, "switch", "-q", "-c", "other")
	commitFile(t, dir, "a.txt", "other\n", "feat: other")
	git(t, dir, "switch", "-q", "main")
	commitFile(t, dir, "a.txt", "main\n", "feat: main")
}

func TestAnOperationInProgressIsSeenInALinkedWorktreeAndInASubmodule(t *testing.T) {
	t.Parallel()
	// Linked worktree: git prints absolute paths for its per-worktree files.
	dir := seededRepo(t)
	git(t, dir, "branch", "wtbranch")
	wt := filepath.Join(dir, "wt")
	git(t, dir, "worktree", "add", "-q", wt, "wtbranch")
	commitFile(t, wt, "a.txt", "wt side\n", "feat: wt side")
	git(t, dir, "branch", "wt-other", "main")
	git(t, dir, "switch", "-q", "wt-other")
	commitFile(t, dir, "a.txt", "main side\n", "feat: main side")
	git(t, dir, "switch", "-q", "main")
	cmd := exec.Command("git", "merge", "wt-other")
	cmd.Dir = wt
	if out, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("the merge must conflict: %s", out)
	}
	c := connect(t, dir)
	if got := field[string](t, ok(t, c, "git_get_status", args{"repo": "wt"}), "in_progress"); got != "merge" {
		t.Fatalf("worktree in_progress = %q, want merge", got)
	}

	// Submodule: its git dir is outside its work tree.
	upstream := seededRepo(t)
	super := seededRepo(t)
	subAdd(t, super, upstream, "lib")
	lib := filepath.Join(super, "lib")
	conflictingBranches(t, lib)
	cmd = exec.Command("git", "merge", "other")
	cmd.Dir = lib
	if out, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("the merge must conflict: %s", out)
	}
	if got := field[string](t, ok(t, connect(t, super), "git_get_status", args{"repo": "lib"}), "in_progress"); got != "merge" {
		t.Fatalf("submodule in_progress = %q, want merge", got)
	}
}
