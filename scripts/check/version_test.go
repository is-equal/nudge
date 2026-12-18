package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// gitRepo makes an empty repository in its own folder and moves the test into it, as the
// release workflow runs the check from the repository root. Git runs with no user or system
// config, so the tests never sign with the person's key.
func gitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for k, v := range map[string]string{"GIT_AUTHOR_NAME": "test", "GIT_AUTHOR_EMAIL": "test@example.invalid", "GIT_COMMITTER_NAME": "test", "GIT_COMMITTER_EMAIL": "test@example.invalid"} {
		t.Setenv(k, v)
	}
	run(t, "git", "init", "-q", "-b", "main")
	return dir
}

func run(t *testing.T, name string, args ...string) {
	t.Helper()
	if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
		t.Fatalf("%s %v: %v %s", name, args, err, out)
	}
}

func commit(t *testing.T, message string) {
	run(t, "git", "commit", "-q", "--allow-empty", "-m", message)
}
func tag(t *testing.T, name string) { run(t, "git", "tag", name) }

func manifest(t *testing.T, version string) {
	t.Helper()
	if err := os.WriteFile("plugin.json", []byte(`{"name": "nudge", "version": "`+version+`"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func version(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := Main(append([]string{"version"}, args...), &out, &errOut)
	return code, strings.TrimSpace(out.String()), errOut.String()
}

func TestTheCommitTypesDecideTheNextVersion(t *testing.T) {
	for _, tc := range []struct {
		name     string
		last     string
		messages []string
		want     string
	}{
		{"the first feature without a tag", "0.0.0", []string{"chore: start", "feat: add a tool"}, "0.1.0"},
		{"only chores, docs and tests", "0.1.0", []string{"chore: tidy", "docs: explain", "test: cover", "ci: build", "refactor: split"}, ""},
		{"a fix", "0.3.1", []string{"fix: handle an empty file"}, "0.3.2"},
		{"a feature after a fix", "0.3.1", []string{"fix: handle an empty file", "feat(git): add a toolset flag"}, "0.4.0"},
		{"a breaking change from 1.0.0", "1.2.3", []string{"feat!: rename every tool"}, "2.0.0"},
		{"a breaking footer", "1.2.3", []string{"fix: change the envelope\n\nBREAKING CHANGE: the errors field is renamed"}, "2.0.0"},
		{"a breaking change before 1.0.0", "0.4.2", []string{"feat!: rename every tool"}, "0.5.0"},
		{"a message that is not a conventional commit", "0.1.0", []string{"Update README.md", "feature: not a known form"}, ""},
		{"a perf commit", "0.1.0", []string{"perf: walk once"}, "0.1.1"},
	} {
		if got := NextVersion(tc.last, tc.messages); got != tc.want {
			t.Errorf("%s: want %q, got %q", tc.name, tc.want, got)
		}
	}
}

func TestTheNotesListEachReleasableSubjectNewestFirst(t *testing.T) {
	got := Notes([]string{"feat: add a toolset flag\n", "docs: explain the flags\n", "fix: handle an empty file\n"})
	if got != "- feat: add a toolset flag\n- fix: handle an empty file\n" {
		t.Fatalf("got %q", got)
	}
}

func TestOnlyTheCommitsAfterTheLastTagCount(t *testing.T) {
	gitRepo(t)
	commit(t, "feat: add a tool")
	tag(t, "v0.1.0")
	commit(t, "feat: add another tool")
	tag(t, "v0.2.0")
	commit(t, "fix: correct a message")
	manifest(t, "0.2.1")
	if code, out, errOut := version(t, "--release"); code != 0 || out != "0.2.1" {
		t.Fatalf("want 0.2.1, got %d %q %q", code, out, errOut)
	}
}

func TestTheCheckPassesWhenTheManifestHasTheVersionTheCommitsCallFor(t *testing.T) {
	gitRepo(t)
	commit(t, "feat: add a tool")
	tag(t, "v0.1.0")
	commit(t, "fix: handle an empty file")
	manifest(t, "0.1.1")
	if code, out, errOut := version(t); code != 0 || out != "" {
		t.Fatalf("want a silent pass, got %d %q %q", code, out, errOut)
	}
}

func TestTheCheckFailsAndNamesTheVersionWhenTheManifestWasNotRaised(t *testing.T) {
	gitRepo(t)
	commit(t, "feat: add a tool")
	tag(t, "v0.1.0")
	commit(t, "feat: add another tool")
	manifest(t, "0.1.0")
	if code, _, errOut := version(t); code != 1 || !strings.Contains(errOut, "0.2.0") {
		t.Fatalf("want exit 1 naming 0.2.0, got %d %q", code, errOut)
	}
}

func TestTheCheckFailsWhenTheManifestIsBelowTheLastTag(t *testing.T) {
	gitRepo(t)
	commit(t, "feat: add a tool")
	tag(t, "v0.3.0")
	manifest(t, "0.2.0")
	if code, _, _ := version(t); code != 1 {
		t.Fatalf("want exit 1, got %d", code)
	}
}

func TestTheCheckAcceptsAManifestRaisedBeyondTheCommits(t *testing.T) {
	gitRepo(t)
	commit(t, "feat: add a tool")
	tag(t, "v0.1.0")
	commit(t, "docs: explain")
	manifest(t, "0.2.0")
	if code, _, errOut := version(t); code != 0 {
		t.Fatalf("want a pass, got %d %q", code, errOut)
	}
}

func TestReleasePrintsTheManifestVersionOnceUntilItIsTagged(t *testing.T) {
	dir := gitRepo(t)
	commit(t, "feat: add a tool")
	manifest(t, "0.1.0")
	notes := filepath.Join(dir, "notes.md")
	if code, out, errOut := version(t, "--release", "--notes", notes); code != 0 || out != "0.1.0" {
		t.Fatalf("want 0.1.0, got %d %q %q", code, out, errOut)
	}
	if body, _ := os.ReadFile(notes); string(body) != "- feat: add a tool\n" {
		t.Fatalf("notes: %q", body)
	}
	tag(t, "v0.1.0")
	commit(t, "docs: explain")
	if code, out, _ := version(t, "--release"); code != 0 || out != "" {
		t.Fatalf("want no release after the tag, got %d %q", code, out)
	}
}

func TestReleaseRefusesAManifestThatWasNotRaised(t *testing.T) {
	gitRepo(t)
	commit(t, "feat: add a tool")
	tag(t, "v0.1.0")
	commit(t, "fix: handle an empty file")
	manifest(t, "0.1.0")
	if code, out, _ := version(t, "--release"); code != 1 || out != "" {
		t.Fatalf("want exit 1 and no version, got %d %q", code, out)
	}
}

func TestNoNotesFileIsWrittenWhenThereIsNoRelease(t *testing.T) {
	dir := gitRepo(t)
	commit(t, "feat: add a tool")
	tag(t, "v0.1.0")
	commit(t, "docs: explain")
	manifest(t, "0.1.0")
	notes := filepath.Join(dir, "notes.md")
	if code, out, _ := version(t, "--release", "--notes", notes); code != 0 || out != "" {
		t.Fatalf("want no release, got %d %q", code, out)
	}
	if _, err := os.Stat(notes); err == nil {
		t.Fatal("no notes file must be written")
	}
}
