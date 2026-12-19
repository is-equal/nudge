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
	if code, out, errOut := version(t, "--next"); code != 0 || out != "0.2.1" {
		t.Fatalf("want 0.2.1, got %d %q %q", code, out, errOut)
	}
}

func TestNextPrintsNothingWhenNoCommitCallsForARelease(t *testing.T) {
	dir := gitRepo(t)
	commit(t, "feat: add a tool")
	tag(t, "v0.1.0")
	commit(t, "docs: explain")
	commit(t, "chore: release v0.1.0")
	notes := filepath.Join(dir, "notes.md")
	if code, out, _ := version(t, "--next", "--notes", notes); code != 0 || out != "" {
		t.Fatalf("want no release, got %d %q", code, out)
	}
	if _, err := os.Stat(notes); err == nil {
		t.Fatal("no notes file must be written")
	}
}

func TestNextWritesTheNotesOfTheFirstRelease(t *testing.T) {
	dir := gitRepo(t)
	commit(t, "feat: add a tool")
	notes := filepath.Join(dir, "notes.md")
	if code, out, errOut := version(t, "--next", "--notes", notes); code != 0 || out != "0.1.0" {
		t.Fatalf("want 0.1.0, got %d %q %q", code, out, errOut)
	}
	if body, _ := os.ReadFile(notes); string(body) != "- feat: add a tool\n" {
		t.Fatalf("notes: %q", body)
	}
}

func TestTheCheckPassesWhenTheManifestHasTheLastTag(t *testing.T) {
	gitRepo(t)
	commit(t, "feat: add a tool")
	tag(t, "v0.1.0")
	commit(t, "fix: handle an empty file")
	manifest(t, "0.1.0")
	if code, out, errOut := version(t); code != 0 || out != "" {
		t.Fatalf("want a silent pass, got %d %q %q", code, out, errOut)
	}
}

// Only the release workflow raises the version, so a hand-raised manifest fails the check.
func TestTheCheckFailsWhenTheManifestWasRaisedByHand(t *testing.T) {
	gitRepo(t)
	commit(t, "feat: add a tool")
	tag(t, "v0.1.0")
	commit(t, "fix: handle an empty file")
	manifest(t, "0.1.1")
	if code, _, errOut := version(t); code != 1 || !strings.Contains(errOut, "the release workflow raises it") {
		t.Fatalf("want exit 1, got %d %q", code, errOut)
	}
}

func TestWriteSetsTheVersionOfEveryManifestAndKeepsTheRest(t *testing.T) {
	dir := kitCopy(t)
	before, _ := os.ReadFile(filepath.Join(dir, "plugins/nudge-git/mcp.json"))
	t.Chdir(dir)
	var out, errOut bytes.Buffer
	if code := Main([]string{"version", "--write", "7.8.9"}, &out, &errOut); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	for _, p := range plugins {
		for _, m := range manifestFiles {
			data, err := loadJSON(filepath.Join(dir, p, m))
			if err != nil || data["version"] != "7.8.9" {
				t.Fatalf("%s/%s: %v %v", p, m, data["version"], err)
			}
		}
	}
	if after, _ := os.ReadFile(filepath.Join(dir, "plugins/nudge-git/mcp.json")); !bytes.Equal(before, after) {
		t.Fatal("the MCP files keep their own --expect-version")
	}
	if problems := CheckManifests(dir); len(problems) != 0 {
		t.Fatalf("the written manifests must agree: %v", problems)
	}
	if code := Main([]string{"version", "--write", "seven"}, &out, &errOut); code != 2 {
		t.Fatalf("a bad version: exit %d", code)
	}
}

func TestTheCheckAcceptsTheVersionThatTheReleaseCommitWrote(t *testing.T) {
	gitRepo(t)
	manifest(t, "0.1.0")
	run(t, "git", "add", "plugin.json")
	commit(t, "feat: add a tool")
	tag(t, "v0.1.0")
	commit(t, "fix: handle an empty file")
	manifest(t, "0.1.1")
	run(t, "git", "add", "plugin.json")
	commit(t, "chore: edit the version")
	if code, _, _ := version(t); code != 1 {
		t.Fatal("a version that another commit wrote must fail")
	}
	run(t, "git", "commit", "-q", "--amend", "-m", ReleaseSubject("0.1.1"))
	if code, _, errOut := version(t); code != 0 {
		t.Fatalf("the release commit's version must pass: %q", errOut)
	}
	if code, out, _ := version(t, "--next"); code != 0 || out != "0.1.1" {
		t.Fatalf("the pending release is still the next one: %q", out)
	}
}

// A plugin may ask for the server that its own release brings, but not for a later one.
func TestAPluginMayExpectTheServerOfTheReleaseItsCommitsMake(t *testing.T) {
	gitRepo(t)
	commit(t, "feat: add a tool")
	tag(t, "v0.1.0")
	commit(t, "feat: protect secret files")
	manifest(t, "0.1.0")
	mcp := func(want string) {
		t.Helper()
		if err := os.MkdirAll("plugins/nudge-filesystem", 0o755); err != nil {
			t.Fatal(err)
		}
		body := `{"mcpServers": {"filesystem": {"command": "filesystem-mcp", "args": ["--expect-version", "` + want + `"]}}}`
		if err := os.WriteFile("plugins/nudge-filesystem/mcp.json", []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mcp("0.2.0")
	if code, _, errOut := version(t); code != 0 {
		t.Fatalf("the server of the next release: want a pass, got %d %q", code, errOut)
	}
	mcp("0.3.0")
	if code, _, errOut := version(t); code != 1 || !strings.Contains(errOut, "expects server 0.3.0, above the version 0.2.0") {
		t.Fatalf("a later server: want exit 1, got %d %q", code, errOut)
	}
}
