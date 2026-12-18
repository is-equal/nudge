package gitops_test

import (
	"bytes"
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

var isolatedHome string

// TestMain isolates the whole test process once: every git command of every test reads only this
// configuration, never the person's own config, hooks, SSH agent or password manager. The
// environment is not changed per test, so the tests can run in parallel.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "git-mcp-home-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(home)
	isolatedHome = home
	global := filepath.Join(home, "gitconfig")
	config := "[init]\n\tdefaultBranch = main\n[user]\n\tname = Test User\n\temail = test@example.com\n[commit]\n\tgpgsign = false\n[tag]\n\tgpgsign = false\n[maintenance]\n\tauto = false\n[gc]\n\tauto = 0\n"
	if err := os.WriteFile(global, []byte(config), 0o644); err != nil {
		panic(err)
	}
	set := map[string]string{"HOME": home, "XDG_CONFIG_HOME": filepath.Join(home, "xdg"), "GIT_CONFIG_GLOBAL": global,
		"GIT_CONFIG_NOSYSTEM": "1", "SSH_AUTH_SOCK": "", "GIT_AUTHOR_NAME": "Test User", "GIT_COMMITTER_NAME": "Test User",
		"GIT_AUTHOR_EMAIL": "test@example.com", "GIT_COMMITTER_EMAIL": "test@example.com"}
	for k, v := range set {
		os.Setenv(k, v)
	}
	// A leftover repository variable would aim every git command at another repository.
	for _, v := range []string{"GIT_DIR", "GIT_INDEX_FILE", "GIT_WORK_TREE", "GIT_CONFIG_COUNT", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES"} {
		os.Unsetenv(v)
	}
	os.Exit(m.Run())
}

// isolate returns the isolated home of the test process.
func isolate(t *testing.T) string {
	t.Helper()
	return isolatedHome
}

func realPath(t *testing.T, p string) string {
	t.Helper()
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return real
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, errb.String())
	}
	return strings.TrimSpace(out.String())
}

func write(t *testing.T, dir, name, content string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// commitMany adds n empty commits to the current branch with one fast-import run.
func commitMany(t *testing.T, dir string, n int) {
	t.Helper()
	branch := git(t, dir, "symbolic-ref", "HEAD")
	var b strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "commit %s\ncommitter Test User <test@example.com> %d +0000\ndata <<EOM\nchore: commit %d\nEOM\n", branch, 1700000000+i, i)
		if i == 0 {
			b.WriteString("from " + branch + "^0\n")
		}
		b.WriteString("\n")
	}
	cmd := exec.Command("git", "fast-import", "--quiet", "--force")
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(b.String())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fast-import: %v\n%s", err, out)
	}
	git(t, dir, "reset", "-q", "--hard")
}

// makeRefs creates the given refs, all at HEAD, with one update-ref --stdin run.
func makeRefs(t *testing.T, dir string, names ...string) {
	t.Helper()
	head := git(t, dir, "rev-parse", "HEAD")
	var b strings.Builder
	for _, n := range names {
		fmt.Fprintf(&b, "create %s %s\n", n, head)
	}
	cmd := exec.Command("git", "update-ref", "--stdin")
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(b.String())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("update-ref: %v\n%s", err, out)
	}
}

func commitFile(t *testing.T, dir, name, content, message string) string {
	t.Helper()
	write(t, dir, name, content)
	git(t, dir, "add", "--", name)
	git(t, dir, "commit", "-q", "-m", message)
	return git(t, dir, "rev-parse", "HEAD")
}

// newRepo makes an empty repository; seededRepo adds one commit.
func newRepo(t *testing.T) string {
	t.Helper()
	isolate(t)
	dir := realPath(t, t.TempDir())
	git(t, dir, "init", "-q")
	return dir
}

func seededRepo(t *testing.T) string {
	t.Helper()
	dir := newRepo(t)
	commitFile(t, dir, "a.txt", "one\ntwo\nthree\n", "feat: add a")
	return dir
}

// withRemote adds a bare repository as origin and pushes main to it.
func withRemote(t *testing.T, dir string) string {
	t.Helper()
	bare := realPath(t, t.TempDir())
	git(t, bare, "init", "-q", "--bare")
	git(t, dir, "remote", "add", "origin", bare)
	git(t, dir, "push", "-q", "-u", "origin", "main")
	return bare
}

func connect(t *testing.T, roots ...string) *mcptest.Client {
	t.Helper()
	return connectWith(t, mcptest.Config("git-mcp", roots...), gitops.Options{}, roots...)
}

func connectWith(t *testing.T, cfg contract.Config, opts gitops.Options, _ ...string) *mcptest.Client {
	t.Helper()
	s, err := contract.NewServer(cfg, "test", &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	if err := gitops.Register(s, opts); err != nil {
		t.Fatal(err)
	}
	return mcptest.Connect(t, s)
}

func destructive(t *testing.T, roots ...string) *mcptest.Client {
	t.Helper()
	cfg := mcptest.Config("git-mcp", roots...)
	cfg.AllowDestructive = true
	return connectWith(t, cfg, gitops.Options{})
}

type args = map[string]any

func ok(t *testing.T, c *mcptest.Client, tool string, a args) mcptest.Reply {
	t.Helper()
	r := c.Call(tool, a)
	if !r.Success {
		t.Fatalf("%s failed: %s %+v", tool, r.Summary, r.Errors)
	}
	return r
}

func wantCode(t *testing.T, r mcptest.Reply, code contract.Code) {
	t.Helper()
	if r.Success || !r.HasError(code) {
		t.Fatalf("want %s, got success=%v summary=%q errors=%+v", code, r.Success, r.Summary, r.Errors)
	}
}

func field[T any](t *testing.T, r mcptest.Reply, key string) T {
	t.Helper()
	var m map[string]any
	r.DataInto(t, &m)
	v, found := m[key].(T)
	if !found {
		t.Fatalf("data has no %q of the wanted type: %v", key, m)
	}
	return v
}

func fileExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

var _ = time.Second

func chmodExec(t *testing.T, path string) {
	t.Helper()
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
}

func gitopsOptions() gitops.Options { return gitops.Options{} }

func smallResponses(t *testing.T, roots ...string) *mcptest.Client {
	t.Helper()
	cfg := mcptest.Config("git-mcp", roots...)
	cfg.MaxResponseBytes = 4096
	return connectWith(t, cfg, gitops.Options{})
}
