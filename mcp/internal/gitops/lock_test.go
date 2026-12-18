package gitops_test

import (
	"bufio"
	"encoding/json"
	"fmt"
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

// holdCommit starts a commit from its own server whose pre-commit hook waits until the test
// removes the returned gate. It returns once the hook runs, so the commit holds the repository
// lock, and a channel that receives the commit's reply.
func holdCommit(t *testing.T, dir string) (gate string, done <-chan mcptest.Reply) {
	t.Helper()
	gate = filepath.Join(t.TempDir(), "gate")
	entered := gate + ".entered"
	write(t, filepath.Dir(gate), "gate", "")
	hook(t, dir, "pre-commit", "touch "+entered+"\ni=0\nwhile [ -e "+gate+" ] && [ $i -lt 600 ]; do sleep 0.05; i=$((i+1)); done\n")
	write(t, dir, "held.txt", "held\n")
	c := connect(t, dir)
	ch := make(chan mcptest.Reply, 1)
	go func() {
		ch <- c.Call("git_create_commit", args{"message": "feat: held", "paths": []string{"held.txt"}})
	}()
	for start := time.Now(); !fileExists(entered); time.Sleep(10 * time.Millisecond) {
		if time.Since(start) > 20*time.Second {
			t.Fatal("the held commit never ran its hook")
		}
	}
	t.Cleanup(func() { os.Remove(gate) })
	return gate, ch
}

// A write call of another server waits while a write call holds the repository, in the same work
// tree, in a linked worktree, which shares the common git directory, and in a submodule; it runs
// once the first call ends.
func TestTwoServersNeverRunWriteCallsOnOneRepositoryAtOnce(t *testing.T) {
	for _, layout := range []string{"same work tree", "linked worktree", "submodule"} {
		t.Run(layout, func(t *testing.T) {
			t.Parallel()
			dir := seededRepo(t)
			target := dir
			switch layout {
			case "linked worktree":
				target = filepath.Join(dir, "wt")
				git(t, dir, "worktree", "add", "-q", "-b", "wtbranch", target)
			case "submodule":
				// A superproject command with submodule.recurse writes into the submodule, so
				// they share one lock.
				subAdd(t, dir, seededRepo(t), "sm")
				target = filepath.Join(dir, "sm")
			}
			gate, held := holdCommit(t, dir)
			other := connect(t, dir)
			second := make(chan mcptest.Reply, 1)
			go func() { second <- other.Call("git_create_branch", args{"repo": target, "name": "feat"}) }()
			select {
			case r := <-second:
				t.Fatalf("the second write call ran while the first held the repository: %+v", r)
			case <-time.After(500 * time.Millisecond):
			}
			if err := os.Remove(gate); err != nil {
				t.Fatal(err)
			}
			if r := <-held; !r.Success {
				t.Fatalf("the held commit failed: %+v", r.Errors)
			}
			if r := <-second; !r.Success {
				t.Fatalf("the second call failed after the first ended: %+v", r.Errors)
			}
		})
	}
}

func TestAReadOnlyCallIsNotBlockedByAWriteCall(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	gate, held := holdCommit(t, dir)
	start := time.Now()
	ok(t, connect(t, dir), "git_get_status", args{})
	ok(t, connect(t, dir), "git_get_log", args{})
	if waited := time.Since(start); waited > 5*time.Second {
		t.Fatalf("the read-only calls took %v while a write call held the repository", waited)
	}
	os.Remove(gate)
	<-held
}

// A write call that cannot get the repository within its time limit answers a retryable
// CONCURRENT_MODIFICATION and changes nothing.
func TestALockWaitThatRunsOutIsARetryableConcurrentModification(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	gate, held := holdCommit(t, dir)
	r := shortTimeout(t, dir, 2*time.Second).Call("git_create_branch", args{"name": "feat"})
	wantCode(t, r, contract.ConcurrentModification)
	if !r.Errors[0].Retryable {
		t.Fatalf("want a retryable error, got %+v", r.Errors)
	}
	if got := git(t, dir, "branch", "--list", "feat"); got != "" {
		t.Fatalf("the branch was created: %q", got)
	}
	os.Remove(gate)
	<-held
}

// A call waits for the lock at most half of its time limit, so the work keeps the other half:
// with the holder's hook at 5s and a limit of 4s, the wait ends at 2s with CONCURRENT_MODIFICATION
// and nothing run, instead of a commit that starts late and times out in its own hook. The second
// server is started first, so its start-up time under load cannot move the result.
func TestALateLockLeavesTheCallHalfItsTimeOrAnswersBeforeItRunsAnything(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	entered := filepath.Join(t.TempDir(), "entered")
	hook(t, dir, "pre-commit", "touch "+entered+"\nsleep 5\n")
	write(t, dir, "a.txt", "a\n")
	write(t, dir, "b.txt", "b\n")
	second := shortTimeout(t, dir, 4*time.Second)
	first := make(chan mcptest.Reply, 1)
	go func() {
		first <- connect(t, dir).Call("git_create_commit", args{"message": "feat: a", "paths": []string{"a.txt"}})
	}()
	for start := time.Now(); !fileExists(entered); time.Sleep(10 * time.Millisecond) {
		if time.Since(start) > 20*time.Second {
			t.Fatal("the first commit never ran its hook")
		}
	}
	r := second.Call("git_create_commit", args{"message": "feat: b", "paths": []string{"b.txt"}})
	wantCode(t, r, contract.ConcurrentModification)
	if r := <-first; !r.Success {
		t.Fatalf("the first commit failed: %+v", r.Errors)
	}
	if got := git(t, dir, "status", "--porcelain", "--", "b.txt"); got != "?? b.txt" {
		t.Fatalf("b.txt = %q, want untracked as before the call", got)
	}
}

// A hook of a git-mcp write sees the lock's key in NUDGE_GIT_MCP_LOCK. A git-mcp started from such
// a hook, which inherits it, refuses a write on the same repository at once, and still reads.
func TestAWriteFromInsideAHookOfAWriteFailsAtOnce(t *testing.T) {
	dir := seededRepo(t)
	seen := filepath.Join(t.TempDir(), "key")
	hook(t, dir, "pre-commit", "printf %s \"$NUDGE_GIT_MCP_LOCK\" > "+seen+"\n")
	write(t, dir, "x.txt", "x\n")
	ok(t, connect(t, dir), "git_create_commit", args{"message": "feat: x", "paths": []string{"x.txt"}})
	key, err := os.ReadFile(seen)
	if err != nil || len(key) == 0 {
		t.Fatalf("the hook saw no lock key: %q %v", key, err)
	}
	t.Setenv("NUDGE_GIT_MCP_LOCK", string(key))
	c := connect(t, dir)
	start := time.Now()
	r := c.Call("git_create_branch", args{"name": "feat"})
	wantCode(t, r, contract.InvalidState)
	if r.Errors[0].Retryable || time.Since(start) > 5*time.Second {
		t.Fatalf("want an at-once, non-retryable error, got %+v after %v", r.Errors, time.Since(start))
	}
	ok(t, c, "git_get_status", args{})
	t.Setenv("NUDGE_GIT_MCP_LOCK", "another-repository")
	ok(t, c, "git_create_branch", args{"name": "feat"})
}

// A state directory that git-mcp cannot use refuses writes and still serves reads: one it cannot
// write to, and one whose lock folder others can enter.
func TestAStateDirectoryThatIsNotUsableRefusesWritesAndServesReads(t *testing.T) {
	for name, prepare := range map[string]func(t *testing.T, state string){
		"not writable": func(t *testing.T, state string) {
			if err := os.Chmod(state, 0o500); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.Chmod(state, 0o700) })
		},
		"lock folder open to others": func(t *testing.T, state string) {
			if err := os.Mkdir(filepath.Join(state, "repo-locks"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(filepath.Join(state, "repo-locks"), 0o755); err != nil {
				t.Fatal(err)
			}
		},
		"lock folder is a link": func(t *testing.T, state string) {
			if err := os.Symlink(t.TempDir(), filepath.Join(state, "repo-locks")); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if os.Getuid() == 0 {
				t.Skip("root ignores the folder modes")
			}
			dir := seededRepo(t)
			state := filepath.Join(t.TempDir(), "state")
			if err := os.Mkdir(state, 0o700); err != nil {
				t.Fatal(err)
			}
			prepare(t, state)
			cfg := mcptest.Config("git-mcp", dir)
			cfg.StateDir = state
			c := connectWith(t, cfg, gitops.Options{})
			wantCode(t, c.Call("git_create_branch", args{"name": "feat"}), contract.PermissionDenied)
			ok(t, c, "git_get_status", args{})
			if got := git(t, dir, "branch", "--list", "feat"); got != "" {
				t.Fatalf("the branch was created: %q", got)
			}
		})
	}
}

// When a server dies in the middle of a commit, the OS frees its lock, but git and its hook run
// on and the commit still lands. The next writer waits until that git has exited.
func TestAWriterWaitsForTheGitThatADeadServerLeftRunning(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	bin := filepath.Join(t.TempDir(), "git-mcp")
	if out, err := exec.Command("go", "build", "-o", bin, "../../cmd/git-mcp").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	marks := t.TempDir()
	entered, finished := filepath.Join(marks, "entered"), filepath.Join(marks, "finished")
	hook(t, dir, "pre-commit", "touch "+entered+"\nsleep 2\ntouch "+finished+"\n")
	write(t, dir, "x.txt", "x\n")
	server := exec.Command(bin, "--root", dir, "--state-dir", filepath.Join(isolatedHome, "state"))
	stdin, err := server.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := server.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Process.Kill(); _ = server.Wait() })
	go func() {
		for sc := bufio.NewScanner(stdout); sc.Scan(); {
		}
	}()
	for i, msg := range []map[string]any{
		{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "test", "version": "1"}}},
		{"jsonrpc": "2.0", "method": "notifications/initialized", "params": map[string]any{}},
		{"jsonrpc": "2.0", "id": 2, "method": "tools/call", "params": map[string]any{"name": "git_create_commit", "arguments": map[string]any{"message": "feat: orphan", "paths": []string{"x.txt"}}}},
	} {
		body, _ := json.Marshal(msg)
		if _, err := fmt.Fprintf(stdin, "%s\n", body); err != nil {
			t.Fatalf("message %d: %v", i, err)
		}
	}
	for start := time.Now(); !fileExists(entered); time.Sleep(10 * time.Millisecond) {
		if time.Since(start) > 20*time.Second {
			t.Fatal("the server's commit never ran its hook")
		}
	}
	if err := server.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = server.Wait()
	ok(t, connect(t, dir), "git_create_branch", args{"name": "after"})
	if !fileExists(finished) {
		t.Fatal("the second server wrote while the dead server's git and hook still ran")
	}
	if got := git(t, dir, "log", "-1", "--format=%s"); !strings.Contains(got, "feat: orphan") {
		t.Fatalf("the orphan commit did not land before the next write: %q", got)
	}
}
