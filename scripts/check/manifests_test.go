package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// kitCopy copies the kit's manifests and marketplaces into a temporary folder, so a test can
// break one file.
func kitCopy(t *testing.T) string {
	t.Helper()
	_, file, _, _ := runtime.Caller(0)
	kit := filepath.Join(filepath.Dir(file), "..", "..")
	dir := t.TempDir()
	files := []string{".claude-plugin/marketplace.json", ".agents/plugins/marketplace.json"}
	for _, p := range plugins {
		for _, m := range manifestFiles {
			files = append(files, filepath.Join(p, m))
		}
		if p != "." {
			for _, m := range mcpFiles {
				files = append(files, filepath.Join(p, m))
			}
		}
	}
	for _, f := range files {
		body, err := os.ReadFile(filepath.Join(kit, f))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, f)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, f), body, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func edit(t *testing.T, dir, file, old, new string) {
	t.Helper()
	path := filepath.Join(dir, file)
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), old) {
		t.Fatalf("%s has no %q", file, old)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(string(body), old, new, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
}

func wantProblem(t *testing.T, dir, part string) {
	t.Helper()
	problems := CheckManifests(dir)
	for _, p := range problems {
		if strings.Contains(p, part) {
			return
		}
	}
	t.Fatalf("want a problem with %q, got %v", part, problems)
}

func TestTheKitManifestsAgree(t *testing.T) {
	if problems := CheckManifests(kitCopy(t)); len(problems) != 0 {
		t.Fatalf("want no problem, got %v", problems)
	}
}

func TestAPluginWhoseManifestsDisagreeOnTheVersionFails(t *testing.T) {
	dir := kitCopy(t)
	edit(t, dir, "plugins/nudge-git/.claude-plugin/plugin.json", `"version": "`, `"version": "9`)
	wantProblem(t, dir, "version differs")
}

func TestPluginsWithDifferentVersionsFail(t *testing.T) {
	dir := kitCopy(t)
	for _, m := range manifestFiles {
		edit(t, dir, filepath.Join("plugins/nudge-git", m), `"version": "`, `"version": "9`)
	}
	wantProblem(t, dir, "different versions")
}

func TestAMarketplaceThatMissesAPluginFails(t *testing.T) {
	dir := kitCopy(t)
	edit(t, dir, ".agents/plugins/marketplace.json", `"name": "nudge-git"`, `"name": "other"`)
	wantProblem(t, dir, "does not list the plugin nudge-git")
}

func TestAnMCPFileThatAsksForAnotherVersionOrServerFails(t *testing.T) {
	dir := kitCopy(t)
	edit(t, dir, "plugins/nudge-git/mcp.json", `"--expect-version",`, `"--other",`)
	wantProblem(t, dir, "mcp.json must pass --expect-version")
	edit(t, dir, "plugins/nudge-filesystem/mcp_config.json", `"command": "filesystem-mcp"`, `"command": "python3"`)
	wantProblem(t, dir, "must start filesystem-mcp from PATH")
}

func TestTheClaudeCodeFileMustPassTheProjectFolder(t *testing.T) {
	dir := kitCopy(t)
	edit(t, dir, "plugins/nudge-git/.mcp.json", `"${CLAUDE_PROJECT_DIR}"`, `"."`)
	wantProblem(t, dir, "--root ${CLAUDE_PROJECT_DIR}")
}

func TestTheCheckRunsFromTheRepositoryRoot(t *testing.T) {
	_, file, _, _ := runtime.Caller(0)
	cmd := exec.Command("go", "run", "./scripts/check", "manifests")
	cmd.Dir = filepath.Join(filepath.Dir(file), "..", "..")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go run ./scripts/check manifests: %v %s", err, out)
	}
}

func TestAnMCPPluginMayExpectAnOlderServerButNotANewerOne(t *testing.T) {
	dir := kitCopy(t)
	for _, f := range mcpFiles {
		edit(t, dir, filepath.Join("plugins/nudge-git", f), `"--expect-version",`, `"--expect-version", "0.0.1", "--old",`)
	}
	if problems := CheckManifests(dir); len(problems) != 0 {
		t.Fatalf("an older expected server must pass, got %v", problems)
	}
	edit(t, dir, "plugins/nudge-git/mcp.json", `"0.0.1"`, `"99.0.0"`)
	wantProblem(t, dir, "the --expect-version of plugins/nudge-git differs")
	wantProblem(t, dir, "expects server 99.0.0, above the plugin's version")
}
