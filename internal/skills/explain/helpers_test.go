package explain

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// project is a git project in a temporary folder, which is the current folder of the test.
type project struct {
	t   *testing.T
	dir string
}

func newProject(t *testing.T, files map[string]string) *project {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	if out, err := exec.Command("git", "init", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	t.Chdir(dir)
	p := &project{t, dir}
	for name, text := range files {
		p.write(name, text)
	}
	return p
}

func (p *project) write(name, text string) string {
	p.t.Helper()
	path := filepath.Join(p.dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		p.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		p.t.Fatal(err)
	}
	return path
}

// run runs `nudge explain ARGS` and returns the exit code, stdout and stderr.
func run(args ...string) (int, string, string) {
	var out, errOut bytes.Buffer
	code := Main(args, &out, &errOut)
	return code, out.String(), errOut.String()
}

// lines is the expected output: one line each, in order.
func lines(l ...string) string {
	if len(l) == 0 {
		return ""
	}
	return strings.Join(l, "\n") + "\n"
}

// expectRun checks the exit code and the whole stdout of a run.
func expectRun(t *testing.T, wantCode int, wantOut string, args ...string) (string, string) {
	t.Helper()
	code, out, errOut := run(args...)
	if code != wantCode || out != wantOut {
		t.Fatalf("nudge explain %s\ngot code %d, stdout:\n%s\nstderr:\n%s\nwant code %d, stdout:\n%s",
			strings.Join(args, " "), code, out, errOut, wantCode, wantOut)
	}
	return out, errOut
}
