//go:build unix

package gitops_test

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func locks(dir string) []string {
	var out []string
	filepath.Walk(filepath.Join(dir, ".git"), func(p string, info os.FileInfo, err error) error {
		if err == nil && strings.HasSuffix(p, ".lock") {
			out = append(out, strings.TrimPrefix(p, dir+"/"))
		}
		return nil
	})
	return out
}

func alive(pidFile string) (int, bool) {
	data, err := os.ReadFile(pidFile)
	if err != nil {
		return 0, false
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(data)))
	return pid, pid > 0 && syscall.Kill(pid, 0) == nil
}

// A reference-transaction hook that hangs in the prepared state makes git hang while it holds the
// ref locks (and, for commit and merge, index.lock). On timeout git gets SIGTERM.
func TestSigtermRemovesTheLocksOfEachWriteCommand(t *testing.T) {
	type tc struct {
		name  string
		setup func(t *testing.T, dir string) (tool string, a args)
	}
	diverge := func(t *testing.T, dir string) {
		git(t, dir, "checkout", "-q", "-b", "feature")
		commitFile(t, dir, "f.txt", "f\n", "feat: f")
		git(t, dir, "checkout", "-q", "main")
		commitFile(t, dir, "m.txt", "m\n", "feat: m")
	}
	cases := []tc{
		{"commit", func(t *testing.T, dir string) (string, args) {
			write(t, dir, "x.txt", "x\n")
			git(t, dir, "add", "x.txt")
			return "git_create_commit", args{"message": "feat: x"}
		}},
		{"commit-paths", func(t *testing.T, dir string) (string, args) {
			write(t, dir, "x.txt", "x\n")
			return "git_create_commit", args{"message": "feat: x", "paths": []string{"x.txt"}}
		}},
		{"merge", func(t *testing.T, dir string) (string, args) {
			diverge(t, dir)
			tok := field[string](t, ok(t, connect(t, dir), "git_preview_merge", args{"source": "feature"}), "state_token")
			return "git_execute_merge", args{"source": "feature", "state_token": tok, "message": "merge"}
		}},
		{"rebase", func(t *testing.T, dir string) (string, args) {
			diverge(t, dir)
			tok := field[string](t, ok(t, connect(t, dir), "git_preview_rebase", args{"onto": "feature"}), "state_token")
			return "git_execute_rebase", args{"onto": "feature", "state_token": tok}
		}},
		{"fetch", func(t *testing.T, dir string) (string, args) {
			withRemote(t, dir)
			other := realPath(t, t.TempDir())
			git(t, other, "clone", "-q", git(t, dir, "remote", "get-url", "origin"), "c")
			commitFile(t, filepath.Join(other, "c"), "n.txt", "n\n", "feat: n")
			git(t, filepath.Join(other, "c"), "push", "-q", "origin", "main")
			return "git_fetch", args{"remote": "origin"}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := seededRepo(t)
			tool, a := c.setup(t, dir)
			pidFile := filepath.Join(t.TempDir(), "pid")
			hook(t, dir, "reference-transaction", "[ \"$1\" = prepared ] || exit 0\necho $$ > "+pidFile+"\nsleep 30\n")
			start := time.Now()
			r := shortTimeout(t, dir, 1500*time.Millisecond).Call(tool, a)
			took := time.Since(start)
			pid, hookAlive := alive(pidFile)
			left := locks(dir)
			t.Logf("%s: success=%v took=%v hook pid=%d alive at return=%v locks at return=%v", c.name, r.Success, took.Round(10*time.Millisecond), pid, hookAlive, left)
			if pid == 0 {
				t.Skip("the hook did not run")
			}
			if hookAlive {
				t.Errorf("the call returned while its hook still ran")
			}
			if len(left) > 0 {
				t.Errorf("locks left after SIGTERM: %v", left)
			}
			if hookAlive {
				syscall.Kill(pid, syscall.SIGKILL)
			}
		})
	}
}

// A hook that ignores SIGTERM and does not hold git's output pipes keeps running after the call has
// returned (and, for commit with paths, after the server removed index.lock).
func TestACallDoesNotReturnWhileAHookThatIgnoresSigtermStillRuns(t *testing.T) {
	dir := seededRepo(t)
	pidFile := filepath.Join(t.TempDir(), "pid")
	mark := filepath.Join(t.TempDir(), "mark")
	hook(t, dir, "pre-commit", "exec >/dev/null 2>&1 </dev/null\ntrap '' TERM\necho $$ > "+pidFile+"\nsleep 1.8\ngit add -A\ntouch "+mark+"\n")
	write(t, dir, "x.txt", "x\n")
	write(t, dir, "other.txt", "o\n")
	r := shortTimeout(t, dir, time.Second).Call("git_create_commit", args{"message": "feat: x", "paths": []string{"x.txt"}})
	_, a := alive(pidFile)
	l := locks(dir)
	time.Sleep(3 * time.Second)
	_, markErr := os.Stat(mark)
	t.Logf("success=%v hook alive at return=%v locks at return=%v hook finished its work after return=%v staged now=%q",
		r.Success, a, l, markErr == nil, git(t, dir, "diff", "--cached", "--name-only"))
	if a {
		t.Errorf("the call returned while its hook still ran")
	}
}

// The same with a plain commit: git exports GIT_INDEX_FILE=.git/index.lock to the hook, so the
// surviving hook's git add writes a new .git/index.lock after git removed its own.
func TestNoIndexLockAppearsAfterAPlainCommitTimedOut(t *testing.T) {
	dir := seededRepo(t)
	pidFile := filepath.Join(t.TempDir(), "pid")
	hook(t, dir, "pre-commit", "exec >/dev/null 2>&1 </dev/null\ntrap '' TERM\necho $$ > "+pidFile+"\nsleep 1.5\ngit add -A\nsleep 30\n")
	write(t, dir, "x.txt", "x\n")
	git(t, dir, "add", "x.txt")
	r := shortTimeout(t, dir, time.Second).Call("git_create_commit", args{"message": "feat: x"})
	_, a := alive(pidFile)
	atReturn := locks(dir)
	time.Sleep(3 * time.Second)
	later := locks(dir)
	t.Logf("success=%v hook alive at return=%v locks at return=%v locks 3s later=%v", r.Success, a, atReturn, later)
	if len(later) > 0 {
		t.Errorf("%v left behind after the call returned", later)
	}
}
