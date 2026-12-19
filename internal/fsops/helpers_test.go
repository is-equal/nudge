package fsops_test

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/is-equal/nudge/internal/contract"
	"github.com/is-equal/nudge/internal/fsops"
	"github.com/is-equal/nudge/internal/mcptest"
)

// env is a server over a root next to an outside directory that no tool may touch.
type env struct {
	t       *testing.T
	base    string
	root    string
	outside string
	state   string
	c       *mcptest.Client
	snap    func(label string, paths ...string) (string, error)
}

type setup struct {
	cfg  func(*contract.Config)
	opts fsops.Options
	// nudge is the content of the root's nudge.yaml, written before the server opens the root.
	nudge string
	// before prepares the root before the server opens it.
	before func(root string)
	// client shapes the test client, such as one that answers questions.
	client mcptest.ClientOptions
}

func newEnv(t *testing.T, tweaks ...func(*setup)) *env {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, base: base, root: filepath.Join(base, "root"), outside: filepath.Join(base, "outside"), state: filepath.Join(base, "state")}
	for _, d := range []string{e.root, e.outside, filepath.Join(base, "root_evil")} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	st := &setup{}
	for _, tw := range tweaks {
		tw(st)
	}
	if st.before != nil {
		st.before(e.root)
	}
	if st.nudge != "" {
		if err := os.WriteFile(filepath.Join(e.root, fsops.ConfigFile), []byte(st.nudge), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg := mcptest.Config("filesystem-mcp", e.root)
	cfg.StateDir = e.state
	if st.cfg != nil {
		st.cfg(&cfg)
	}
	s, err := contract.NewServer(cfg, "test", mcptest.Discard)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := fsops.RegisterForTest(s, st.opts)
	if err != nil {
		t.Fatal(err)
	}
	e.snap = snap
	e.c = mcptest.ConnectWith(t, s, st.client)
	return e
}

func withConfig(f func(*contract.Config)) func(*setup) { return func(s *setup) { s.cfg = f } }
func withOptions(o fsops.Options) func(*setup)         { return func(s *setup) { s.opts = o } }
func allowDestructive(c *contract.Config)              { c.AllowDestructive = true }
func withNudge(yaml string) func(*setup)               { return func(s *setup) { s.nudge = yaml } }
func beforeOpen(f func(root string)) func(*setup)      { return func(s *setup) { s.before = f } }
func withClient(o mcptest.ClientOptions) func(*setup)  { return func(s *setup) { s.client = o } }

func (e *env) put(rel, content string) string {
	e.t.Helper()
	p := filepath.Join(e.root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		e.t.Fatal(err)
	}
	// WriteFile applies the umask of the machine; a test that reads the mode needs a fixed one.
	if err := os.Chmod(p, 0o644); err != nil {
		e.t.Fatal(err)
	}
	return p
}

func (e *env) get(rel string) string {
	e.t.Helper()
	b, err := os.ReadFile(filepath.Join(e.root, rel))
	if err != nil {
		e.t.Fatal(err)
	}
	return string(b)
}

func (e *env) exists(rel string) bool {
	_, err := os.Lstat(filepath.Join(e.root, rel))
	return err == nil
}

func (e *env) link(rel, target string) {
	e.t.Helper()
	if err := os.Symlink(target, filepath.Join(e.root, rel)); err != nil {
		e.t.Fatal(err)
	}
}

// snapshot hashes every file under dir, to show that nothing changed.
func snapshot(t *testing.T, dir string) string {
	t.Helper()
	var lines []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		line := p
		if d.Type().IsRegular() {
			b, _ := os.ReadFile(p)
			sum := sha256.Sum256(b)
			line += " " + hex.EncodeToString(sum[:])
		}
		lines = append(lines, line)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

func sum(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func decode[T any](t *testing.T, r mcptest.Reply) T {
	t.Helper()
	var v T
	r.DataInto(t, &v)
	return v
}

type applyData struct {
	BackupID   string `json:"backup_id"`
	RolledBack bool   `json:"rolled_back"`
	Results    []struct {
		Index     int           `json:"index"`
		Success   bool          `json:"success"`
		Change    string        `json:"change"`
		ErrorCode contract.Code `json:"error_code"`
	} `json:"results"`
}

func (e *env) apply(args map[string]any) (mcptest.Reply, applyData) {
	e.t.Helper()
	r := e.c.Call("filesystem_apply_changes", args)
	var d applyData
	if string(r.Data) != "null" && len(r.Data) > 0 {
		r.DataInto(e.t, &d)
	}
	return r, d
}

func ch(kv ...any) map[string]any {
	m := map[string]any{}
	for i := 0; i < len(kv); i += 2 {
		m[kv[i].(string)] = kv[i+1]
	}
	return m
}

func changes(c ...map[string]any) map[string]any {
	list := make([]any, len(c))
	for i, x := range c {
		list[i] = x
	}
	return map[string]any{"changes": list}
}

func writeFile(p, content string) error { return os.WriteFile(p, []byte(content), 0o644) }
func readFile(p string) (string, error) {
	b, err := os.ReadFile(p)
	return string(b), err
}

func containsText(r mcptest.Reply, s string) bool { return strings.Contains(string(r.Data), s) }

func (e *env) holdProjectLock() func() {
	e.t.Helper()
	release, err := fsops.HoldWriter(e.root, filepath.Join(e.root, "a.txt"), false, e.projectStateDir())
	if err != nil {
		e.t.Fatal(err)
	}
	return release
}

// backupDir is where the server keeps the backups of this env's project.
func (e *env) backupDir() string {
	return filepath.Join(e.state, fsops.ProjectKey([]string{e.root}), "backups")
}

// projectStateDir is the state directory of this env's project, where the turnstile is.
func (e *env) projectStateDir() string {
	return filepath.Join(e.state, fsops.ProjectKey([]string{e.root}))
}

// backup saves the state of the paths as an apply would, and returns the backup id.
func (e *env) backup(paths ...string) string {
	e.t.Helper()
	return e.backupLabeled("", paths...)
}

func (e *env) backupLabeled(label string, paths ...string) string {
	e.t.Helper()
	id, err := e.snap(label, paths...)
	if err != nil {
		e.t.Fatal(err)
	}
	return id
}
