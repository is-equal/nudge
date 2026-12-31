package doctor

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTheDoctorWritesNoFile(t *testing.T) {
	root := newProject(t)
	gitIn(t, root, "add", "AGENTS.md")
	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(root, "AGENTS.md"), past, past); err != nil {
		t.Fatal(err)
	}
	snapshot := func() map[string]time.Time {
		out := map[string]time.Time{}
		filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if info, err := d.Info(); err == nil && d.Type()&fs.ModeSymlink == 0 {
				out[p] = info.ModTime()
			}
			return nil
		})
		return out
	}
	before := snapshot()
	doctorCmd("dev", "ai", root, "--changed", "--kit", kit)
	after := snapshot()
	for p, mtime := range before {
		if !after[p].Equal(mtime) {
			t.Errorf("%s changed", p)
		}
	}
	if len(after) != len(before) {
		t.Errorf("%d files before, %d after", len(before), len(after))
	}
}

func TestTheDoctorCommandLine(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, root string)
		args  func(root string) []string
		code  int
		has   []string
		lacks []string
	}{
		{name: "an error gives exit code 1",
			setup: func(t *testing.T, root string) { put(t, root, ".gitignore", "") },
			args:  func(root string) []string { return []string{"ai", root, "--kit", kit} }, code: 1,
			has: []string{"nudge doctor ai: ", "error  HANDOFF.md is not ignored", "1 errors, 0 warnings"}},
		{name: "a clean project gives exit code 0, with the flags before the path",
			args: func(root string) []string { return []string{"--kit=" + kit, "--changed", root} },
			has:  []string{"0 errors, 0 warnings", "changed agent files:\n  "}},
		{name: "without the kit the comparisons are skipped",
			setup: func(t *testing.T, root string) {
				edit(t, root, "AGENTS.md", "Cost, secrets,", "Cost, secrets, pushes,")
			},
			args: func(root string) []string { return []string{"ai", root} },
			has:  []string{"kit not found"}, lacks: []string{"kit block"}},
		{name: "a second path is a usage error",
			args: func(root string) []string { return []string{"ai", root, root} }, code: 2, has: []string{"too many arguments"}},
		{name: "a path that is no folder is a usage error",
			args: func(root string) []string { return []string{filepath.Join(root, "Makefile")} }, code: 2, has: []string{"is not a folder"}},
		{name: "an unknown flag is a usage error",
			args: func(root string) []string { return []string{"--nope", root} }, code: 2, has: []string{"usage: nudge doctor"}},
		{name: "help prints the usage",
			args: func(root string) []string { return []string{"--help"} }, code: 0, has: []string{"usage: nudge doctor", "--kit DIR"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := newProject(t)
			if tc.setup != nil {
				tc.setup(t, root)
			}
			code, out := doctorCmd("dev", tc.args(root)...)
			if code != tc.code {
				t.Errorf("exit %d, want %d\n%s", code, tc.code, out)
			}
			for _, s := range tc.has {
				if !strings.Contains(out, s) {
					t.Errorf("want %q in:\n%s", s, out)
				}
			}
			for _, s := range tc.lacks {
				if strings.Contains(out, s) {
					t.Errorf("want no %q in:\n%s", s, out)
				}
			}
		})
	}
}

func TestChangedListsTheAgentFilesOfASubfolderProject(t *testing.T) {
	outer := resolve(t.TempDir())
	gitIn(t, outer, "init", "-q")
	root := newProject(t)
	remove(t, root, ".git")
	if err := os.Rename(root, filepath.Join(outer, "sub")); err != nil {
		t.Fatal(err)
	}
	put(t, outer, "AGENTS.md", "outside the project\n")
	_, out := doctorCmd("dev", "ai", filepath.Join(outer, "sub"), "--changed", "--kit", kit)
	if !strings.Contains(out, "\n  AGENTS.md\n") || !strings.Contains(out, "\n  .claude/rules\n") {
		t.Fatalf("want the project's AGENTS.md and .claude/rules, relative to it:\n%s", out)
	}
}

func TestAnOlderBinaryWarnsWithTheUpdateCommand(t *testing.T) {
	cases := []struct {
		version string
		warn    bool
	}{{"0.0.1", true}, {"999.0.0", false}, {"dev", false}, {"not-a-version", false}}
	root := newProject(t)
	for _, tc := range cases {
		for name, run := range map[string]func() string{
			"doctor": func() string { _, out := doctorCmd(tc.version, root, "--kit", kit); return out },
			"sync": func() string {
				var out strings.Builder
				SyncMain(tc.version, []string{root, "--kit", kit}, &out, &out)
				return out.String()
			},
		} {
			out := run()
			first, _, _ := strings.Cut(out, "\n")
			got := strings.HasPrefix(first, "warn nudge "+tc.version+" is older than the kit ") &&
				strings.Contains(first, "; run the nudge install script again with the version ")
			if got != tc.warn {
				t.Errorf("%s %s: first line %q, want a warning: %v", name, tc.version, first, tc.warn)
			}
		}
	}
}

func TestABinaryAPatchBehindTheKitGetsANoteAndAMinorBehindAWarning(t *testing.T) {
	fake := t.TempDir()
	for _, f := range []string{"templates/AGENTS.md", "templates/rules/agent-instructions.md"} {
		data, err := os.ReadFile(filepath.Join(kit, f))
		if err != nil {
			t.Fatal(err)
		}
		put(t, fake, f, string(data))
	}
	put(t, fake, "plugin.json", `{"name": "nudge", "version": "1.4.2"}`)
	root := newProject(t)
	for version, want := range map[string]string{
		"1.4.1": "note nudge 1.4.1 is a patch behind the kit 1.4.2, which only fixes bugs; to update, run the nudge install script again with the version 1.4.2",
		"1.3.9": "warn nudge 1.3.9 is older than the kit 1.4.2; run the nudge install script again with the version 1.4.2",
		"1.4.2": "",
	} {
		for name, run := range map[string]func() string{
			"doctor": func() string { _, out := doctorCmd(version, root, "--kit", fake); return out },
			"sync": func() string {
				var out strings.Builder
				SyncMain(version, []string{root, "--kit", fake, "--check"}, &out, &out)
				return out.String()
			},
		} {
			first, _, _ := strings.Cut(run(), "\n")
			if got := strings.HasPrefix(first, "note nudge") || strings.HasPrefix(first, "warn nudge"); got != (want != "") || (want != "" && !strings.HasPrefix(first, want)) {
				t.Errorf("%s %s: first line %q, want %q", name, version, first, want)
			}
		}
	}
}

func TestNudgeKitGivesTheKitWhenTheFlagIsMissing(t *testing.T) {
	root := newProject(t)
	t.Setenv("NUDGE_KIT", kit)
	if _, out := doctorCmd("dev", root); !strings.Contains(out, "kit block handoff v1") {
		t.Fatalf("want the kit comparisons:\n%s", out)
	}
	if code, out := syncCmd(root); code != 0 {
		t.Fatalf("sync: exit %d\n%s", code, out)
	}
	t.Setenv("NUDGE_KIT", "")
	var out strings.Builder
	if code := SyncMain("dev", []string{root}, &out, &out); code != 2 || !strings.Contains(out.String(), "kit not found") {
		t.Fatalf("sync without a kit: exit %d\n%s", code, out.String())
	}
}

func TestTheDoctorFindsTheKitOfTheInstalledPlugin(t *testing.T) {
	config := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", config)
	if got := installedKit("0.6.0"); got != "" {
		t.Fatalf("no plugin is installed, got %q", got)
	}
	for _, v := range []string{"0.5.1", "0.6.0", "0.10.0", "broken"} {
		dir := filepath.Join(config, "plugins", "cache", "nudge", "nudge", v, "templates", "rules")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if v == "broken" {
			continue
		}
		for _, f := range []string{filepath.Join(dir, "..", "AGENTS.md"), filepath.Join(dir, "agent-instructions.md")} {
			if err := os.WriteFile(f, []byte("# kit\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	for version, want := range map[string]string{"0.6.0": "0.6.0", "0.5.1": "0.5.1", "0.7.3": "0.10.0", "dev": "0.10.0"} {
		if got := filepath.Base(installedKit(version)); got != want {
			t.Errorf("binary %s: want the kit %s, got %s", version, want, got)
		}
	}
	var out strings.Builder
	if kit := openKit(&out, "0.6.0", ""); filepath.Base(kit) != "0.6.0" || !strings.Contains(out.String(), "note kit: ") {
		t.Fatalf("openKit must use the installed plugin and say so: %q %q", kit, out.String())
	}
}
