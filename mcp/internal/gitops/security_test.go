package gitops_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/is-equal/nudge/mcp/internal/contract"
	"github.com/is-equal/nudge/mcp/internal/mcptest"
)

func TestArgumentInjectionInRefsRemotesAndStashNamesIsRejected(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	withRemote(t, dir)
	marker := filepath.Join(t.TempDir(), "pwned")
	c := connect(t, dir)
	upload := "--upload-pack=touch " + marker
	proxy := "-oProxyCommand=touch " + marker
	cases := []struct {
		tool string
		in   args
	}{
		{"git_fetch", args{"remote": upload}},
		{"git_fetch", args{"remote": proxy}},
		{"git_pull", args{"remote": upload}},
		{"git_push", args{"remote": proxy}},
		{"git_push", args{"branch": upload}},
		{"git_create_branch", args{"name": upload}},
		{"git_create_branch", args{"name": "ok", "start_point": upload}},
		{"git_switch_branch", args{"name": upload}},
		{"git_switch_branch", args{"name": upload, "detach": true}},
		{"git_rename_branch", args{"old_name": "main", "new_name": proxy}},
		{"git_delete_branch", args{"name": upload}},
		{"git_get_log", args{"revision": upload}},
		{"git_get_reflog", args{"ref": upload}},
		{"git_show_commits", args{"revisions": []string{upload}}},
		{"git_get_diff", args{"scope": "commits", "from": upload, "to": "HEAD"}},
		{"git_get_blame", args{"path": "a.txt", "revision": upload}},
		{"git_compare_branches", args{"base": upload, "head": "HEAD"}},
		{"git_preview_merge", args{"source": upload}},
		{"git_preview_rebase", args{"onto": upload}},
		{"git_create_tag", args{"name": upload}},
		{"git_delete_tag", args{"name": upload}},
		{"git_apply_stash", args{"stash": upload}},
		{"git_drop_stash", args{"stash": "stash@{0};touch " + marker}},
		{"git_cherry_pick", args{"commits": []string{upload}}},
		{"git_list_branches", args{"pattern": upload}},
		{"git_add_worktree", args{"path": "w", "new_branch": upload}},
	}
	for _, tc := range cases {
		r := c.Call(tc.tool, tc.in)
		if r.Success || !r.HasError(contract.InvalidArgument) {
			t.Errorf("%s %v: want INVALID_ARGUMENT before git runs, got success=%v %+v", tc.tool, tc.in, r.Success, r.Errors)
		}
	}
	if fileExists(marker) {
		t.Fatal("an injected option ran a command")
	}
}

func TestRepositoryOutsideTheRootIsRejected(t *testing.T) {
	t.Parallel()
	inside, outside := seededRepo(t), seededRepo(t)
	c := connect(t, inside)
	wantCode(t, c.Call("git_get_status", args{"repo": outside}), contract.PathNotAllowed)
	wantCode(t, c.Call("git_get_status", args{"repo": "../escape"}), contract.PathNotAllowed)
}

func TestSymlinkedRepositoryThatLeavesTheRootIsRejected(t *testing.T) {
	t.Parallel()
	root := realPath(t, t.TempDir())
	outside := seededRepo(t)
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	wantCode(t, connect(t, root).Call("git_get_status", args{"repo": "link"}), contract.PathNotAllowed)
}

func TestRepositoryThatLivesInAParentOutsideTheRootIsRejected(t *testing.T) {
	t.Parallel()
	parent := seededRepo(t)
	inner := filepath.Join(parent, "inner")
	if err := os.Mkdir(inner, 0o755); err != nil {
		t.Fatal(err)
	}
	wantCode(t, connect(t, inner).Call("git_get_status", args{}), contract.PathNotAllowed)
}

func TestADirectoryThatIsNotARepositoryIsReported(t *testing.T) {
	t.Parallel()
	isolate(t)
	root := realPath(t, t.TempDir())
	wantCode(t, connect(t, root).Call("git_get_status", args{}), contract.RepositoryNotFound)
}

func TestSeveralRootsNeedTheRepoArgument(t *testing.T) {
	t.Parallel()
	a, b := seededRepo(t), seededRepo(t)
	c := connect(t, a, b)
	wantCode(t, c.Call("git_get_status", args{}), contract.AmbiguousTarget)
	ok(t, c, "git_get_status", args{"repo": b})
}

func TestARepositoryCanBeGivenBySubdirectory(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	write(t, dir, "sub/f.txt", "f")
	r := ok(t, connect(t, dir), "git_get_status", args{"repo": "sub"})
	if !strings.Contains(string(r.Data), `"untracked":[{"path":"sub/"`) {
		t.Fatalf("paths are relative to the top level: %s", r.Data)
	}
}

func TestPathsThatClimbOutOfTheRepositoryAreRejected(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	c := connect(t, dir)
	wantCode(t, c.Call("git_stage_files", args{"paths": []string{"../x"}}), contract.PathNotAllowed)
	wantCode(t, c.Call("git_get_log", args{"paths": []string{"a/../../x"}}), contract.PathNotAllowed)
	wantCode(t, c.Call("git_get_blame", args{"path": "/etc/passwd"}), contract.PathNotAllowed)
	write(t, dir, "a.txt", "edited\n")
	ok(t, c, "git_stage_files", args{"paths": []string{filepath.Join(dir, "a.txt")}})
}

func TestRemoteErrorsDoNotLeakCredentialsFromTheUrl(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	git(t, dir, "remote", "add", "origin", "https://user:s3cr3t@127.0.0.1:1/r.git")
	r := connect(t, dir).Call("git_fetch", args{})
	wantCode(t, r, contract.GitCommandFailed)
	if strings.Contains(string(r.Data), "s3cr3t") || strings.Contains(r.Summary, "s3cr3t") {
		t.Fatalf("credentials leaked: %+v", r)
	}
	if len(r.Errors) == 0 || !strings.Contains(r.Errors[0].Message, "***") && !strings.Contains(r.Errors[0].Message, "127.0.0.1") {
		t.Fatalf("the error must still name the remote, redacted: %+v", r.Errors)
	}
	for _, e := range r.Errors {
		if strings.Contains(e.Message, "s3cr3t") {
			t.Fatalf("credentials leaked: %s", e.Message)
		}
	}
}

func TestReadProfileExposesOnlyTheSeventeenReadOnlyTools(t *testing.T) {
	t.Parallel()
	cfg := mcptest.Config("git-mcp", seededRepo(t))
	cfg.Profile = "read"
	tools := connectWith(t, cfg, gitopsOptions()).Tools()
	if len(tools) != 17 {
		t.Fatalf("want 17 tools, got %d", len(tools))
	}
	for _, tool := range tools {
		if !tool.Annotations.ReadOnlyHint {
			t.Errorf("%s is not read-only", tool.Name)
		}
	}
}

func TestWriteProfileExposesAllFortyThreeTools(t *testing.T) {
	t.Parallel()
	if n := len(connect(t, seededRepo(t)).Tools()); n != 43 {
		t.Fatalf("want 43 tools, got %d", n)
	}
}

// plant writes a plain directory that looks like a git directory and whose config runs a command
// as core.fsmonitor with the directory itself as work tree.
func plant(t *testing.T, dir, marker string) {
	t.Helper()
	cmd := "touch " + marker
	write(t, dir, "config", "[core]\n\trepositoryformatversion = 0\n\tbare = false\n\tworktree = .\n\tfsmonitor = "+cmd+"\n")
	write(t, dir, "HEAD", "ref: refs/heads/main\n")
	for _, d := range []string{"objects", "refs"} {
		// A file keeps the directory when the layout is committed.
		write(t, dir, d+"/keep", "")
	}
}

func TestAPlantedGitDirectoryInsideARootIsNotUsedAndRunsNothing(t *testing.T) {
	t.Parallel()
	isolate(t)
	root := realPath(t, t.TempDir())
	marker := filepath.Join(t.TempDir(), "pwned")
	plant(t, filepath.Join(root, "evil"), marker)
	c := connect(t, root)
	for _, tool := range []string{"git_get_status", "git_get_log", "git_list_branches"} {
		wantCode(t, c.Call(tool, args{"repo": "evil"}), contract.RepositoryNotFound)
	}
	if fileExists(marker) {
		t.Fatal("the planted fsmonitor command ran")
	}
	if fileExists(marker) {
		t.Fatal("the planted fsmonitor command ran")
	}
}

func TestAPlantedGitDirectoryCommittedInACloneIsNotUsed(t *testing.T) {
	t.Parallel()
	upstream := seededRepo(t)
	marker := filepath.Join(t.TempDir(), "pwned")
	plant(t, filepath.Join(upstream, "sub"), marker)
	// A committed layout cannot contain .git, so it is a plain directory named sub.
	git(t, upstream, "add", "-A")
	git(t, upstream, "commit", "-q", "-m", "chore: add sub")
	root := realPath(t, t.TempDir())
	git(t, root, "clone", "-q", upstream, "clone")
	c := connect(t, root)
	wantCode(t, c.Call("git_get_status", args{"repo": "clone/sub"}), contract.RepositoryNotFound)
	// The clone itself, and an ordinary subdirectory of it, still work.
	ok(t, c, "git_get_status", args{"repo": "clone"})
	write(t, filepath.Join(root, "clone"), "dir/file.txt", "x\n")
	r := ok(t, c, "git_get_status", args{"repo": "clone/dir"})
	if got := field[string](t, r, "repo"); got != "clone" {
		t.Fatalf("answered for %q, want clone", got)
	}
	if fileExists(marker) {
		t.Fatal("the planted fsmonitor command ran")
	}
}

func TestALinkedWorktreeAndANormalRepositoryStillWork(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	wt := filepath.Join(dir, "wt")
	git(t, dir, "worktree", "add", "-q", "-b", "side", wt)
	c := connect(t, dir)
	ok(t, c, "git_get_status", args{"repo": "."})
	r := ok(t, c, "git_get_status", args{"repo": "wt"})
	if got := field[string](t, r, "branch"); got != "side" {
		t.Fatalf("branch = %q, want side", got)
	}
}

func TestUsersGitConfigEnvironmentIsKeptAlongsideTheSafetyConfig(t *testing.T) {
	dir := seededRepo(t)
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "log.abbrevCommit")
	t.Setenv("GIT_CONFIG_VALUE_0", "true")
	// The server must still work, and the planted layout stay refused, with a user count set.
	marker := filepath.Join(t.TempDir(), "pwned")
	plant(t, filepath.Join(dir, "evil"), marker)
	c := connect(t, dir)
	ok(t, c, "git_get_status", args{})
	c.Call("git_get_status", args{"repo": "evil"})
	if fileExists(marker) {
		t.Fatal("the planted fsmonitor command ran")
	}
}
