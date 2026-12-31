package doctor

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestMain isolates git once for the whole test process: every git command reads only an empty
// configuration, never the person's own config, hooks or signing key.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "nudge-doctor-home-")
	if err != nil {
		panic(err)
	}
	set := map[string]string{"HOME": home, "USERPROFILE": home, "CLAUDE_CONFIG_DIR": "", "XDG_CONFIG_HOME": filepath.Join(home, "xdg"),
		"GIT_CONFIG_GLOBAL": os.DevNull, "GIT_CONFIG_NOSYSTEM": "1", "SSH_AUTH_SOCK": "",
		"GIT_AUTHOR_NAME": "Test User", "GIT_COMMITTER_NAME": "Test User",
		"GIT_AUTHOR_EMAIL": "test@example.com", "GIT_COMMITTER_EMAIL": "test@example.com"}
	for k, v := range set {
		os.Setenv(k, v)
	}
	for _, v := range []string{"NUDGE_KIT", "GIT_DIR", "GIT_INDEX_FILE", "GIT_WORK_TREE", "GIT_CONFIG_COUNT"} {
		os.Unsetenv(v)
	}
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}

// kit is the root of this repository, which holds the kit templates.
var kit = func() string {
	_, file, _, _ := runtime.Caller(0)
	return resolve(filepath.Join(filepath.Dir(file), "..", "..", ".."))
}()

// cleanAgentsMD returns the kit template with its project sections filled, as setup writes it.
func cleanAgentsMD(t *testing.T) string {
	t.Helper()
	text := read(t, filepath.Join(kit, "templates", "AGENTS.md"))
	for _, s := range [][2]string{
		{"Project", "A small sample service."},
		{"Checks", "- `make test`"},
		{"Conventions", "- Conventional Commits."},
	} {
		start := strings.Index(text, "## "+s[0]+"\n")
		guidance := start + strings.Index(text[start:], "<!--")
		end := guidance + strings.Index(text[guidance:], "-->") + 3
		text = text[:guidance] + s[1] + text[end:]
	}
	return text
}

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// put writes a file of the project; name is a slash path relative to root.
func put(t *testing.T, root, name, text string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func get(t *testing.T, root, name string) string {
	t.Helper()
	return read(t, filepath.Join(root, filepath.FromSlash(name)))
}

func symlink(t *testing.T, target, root, name string) {
	t.Helper()
	if err := os.Symlink(target, filepath.Join(root, filepath.FromSlash(name))); err != nil {
		t.Fatal(err)
	}
}

func mkdir(t *testing.T, root, name string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(name)), 0o755); err != nil {
		t.Fatal(err)
	}
}

func remove(t *testing.T, root, name string) {
	t.Helper()
	if err := os.RemoveAll(filepath.Join(root, filepath.FromSlash(name))); err != nil {
		t.Fatal(err)
	}
}

func copyTree(t *testing.T, from, to string) {
	t.Helper()
	if err := os.CopyFS(to, os.DirFS(from)); err != nil {
		t.Fatal(err)
	}
}

// edit replaces the first old in the file with new; old must be there.
func edit(t *testing.T, root, name, old, new string) {
	t.Helper()
	text := get(t, root, name)
	if !strings.Contains(text, old) {
		t.Fatalf("%s has no %q", name, old)
	}
	put(t, root, name, strings.Replace(text, old, new, 1))
}

// newProject returns a git project set up like the setup skill writes it.
func newProject(t *testing.T) string {
	t.Helper()
	root := resolve(t.TempDir())
	gitIn(t, root, "init", "-q")
	put(t, root, "AGENTS.md", cleanAgentsMD(t))
	copyTree(t, filepath.Join(kit, "templates", "rules"), filepath.Join(root, ".agents", "rules"))
	put(t, root, "Makefile", "test:\n\tgo test ./...\n")
	put(t, root, ".gitignore", "HANDOFF.md\n")
	put(t, root, "CLAUDE.md", "@AGENTS.md\n")
	mkdir(t, root, ".claude")
	symlink(t, "../.agents/rules", root, ".claude/rules")
	return root
}

// makeClaudeOnly turns the shared-layout project into the Claude-only layout, as setup writes it.
func makeClaudeOnly(t *testing.T, root string) {
	t.Helper()
	put(t, root, "CLAUDE.md", strings.ReplaceAll(get(t, root, "AGENTS.md"), ".agents/rules/", ".claude/rules/"))
	remove(t, root, "AGENTS.md")
	remove(t, root, ".claude/rules")
	if err := os.Rename(filepath.Join(root, ".agents", "rules"), filepath.Join(root, ".claude", "rules")); err != nil {
		t.Fatal(err)
	}
	remove(t, root, ".agents")
}

// handoffBlock returns the text from the begin marker of the handoff block to the end of the file.
func handoffBlock(t *testing.T, root string) string {
	t.Helper()
	text := get(t, root, "AGENTS.md")
	return text[strings.Index(text, "<!-- nudge:begin handoff"):]
}

// lines returns the findings of a kind ("error", "warn", "ok", "note").
func lines(r *report, kind string) []string {
	var out []string
	for _, line := range r.lines {
		if strings.HasPrefix(line, kind+" ") {
			out = append(out, line)
		}
	}
	return out
}

// hasLine reports whether a line of the kind holds every part.
func hasLine(r *report, kind string, parts ...string) bool {
	for _, line := range lines(r, kind) {
		all := true
		for _, p := range parts {
			all = all && strings.Contains(line, p)
		}
		if all {
			return true
		}
	}
	return false
}

// doctorCmd runs `nudge doctor ARGS` and returns the exit code and stdout and stderr together.
func doctorCmd(version string, args ...string) (int, string) {
	var out bytes.Buffer
	code := Main(version, args, &out, &out)
	return code, out.String()
}

// syncCmd runs `nudge sync ARGS PATH --kit KIT`.
func syncCmd(root string, args ...string) (int, string) {
	var out bytes.Buffer
	code := SyncMain("dev", append(args, root, "--kit", kit), &out, &out)
	return code, out.String()
}

// finding is an expected line of the report: its kind and parts of its text.
type finding struct {
	kind  string
	parts []string
}

func errorWith(parts ...string) finding { return finding{"error", parts} }
func warnWith(parts ...string) finding  { return finding{"warn", parts} }

// doctorCase is a project change and the report that the doctor must give after it.
type doctorCase struct {
	name     string
	setup    func(t *testing.T, root string)
	want     []finding
	noErrors bool // the report has no error
	noWarns  bool // the report has no warning
	errors   int  // when > 0, the exact number of errors
}

// runDoctorCases runs the doctor on a fresh project per case, against the kit of this repository.
func runDoctorCases(t *testing.T, cases []doctorCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := newProject(t)
			if tc.setup != nil {
				tc.setup(t, root)
			}
			r := run(root, kit)
			report := strings.Join(r.lines, "\n")
			for _, f := range tc.want {
				if !hasLine(r, f.kind, f.parts...) {
					t.Errorf("want a %s line with %q, got:\n%s", f.kind, f.parts, report)
				}
			}
			if tc.noErrors && r.errors > 0 {
				t.Errorf("want no error, got:\n%s", strings.Join(lines(r, "error"), "\n"))
			}
			if tc.noWarns && r.warnings > 0 {
				t.Errorf("want no warning, got:\n%s", strings.Join(lines(r, "warn"), "\n"))
			}
			if tc.errors > 0 && r.errors != tc.errors {
				t.Errorf("want %d errors, got:\n%s", tc.errors, strings.Join(lines(r, "error"), "\n"))
			}
		})
	}
}
