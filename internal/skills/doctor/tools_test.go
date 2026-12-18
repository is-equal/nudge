package doctor

import (
	"os"
	"path/filepath"
	"testing"
)

// recordTools writes the line "Agent tools: NAMES." into the Project section.
func recordTools(names string, then func(t *testing.T, root string)) func(t *testing.T, root string) {
	return func(t *testing.T, root string) {
		edit(t, root, "AGENTS.md", "A small sample service.", "A small sample service.\n\nAgent tools: "+names+".")
		if then != nil {
			then(t, root)
		}
	}
}

func TestTheDoctorChecksOnlyTheFilesOfTheProjectsAgentTools(t *testing.T) {
	runDoctorCases(t, []doctorCase{
		{name: "an unlisted Claude Code skips the Claude checks",
			setup: recordTools("Codex", func(t *testing.T, root string) { put(t, root, "CLAUDE.md", "# Notes\n") }),
			want:  []finding{warnWith("CLAUDE.md exists, but Agent tools does not name Claude Code")}, noErrors: true},
		{name: "a listed Claude Code without CLAUDE.md is an error",
			setup: recordTools("Claude Code, Codex", func(t *testing.T, root string) { remove(t, root, "CLAUDE.md") }),
			want:  []finding{errorWith("CLAUDE.md is missing")}},
		{name: "the rule trigger is not checked without Antigravity",
			setup: recordTools("Claude Code, Codex", goRule("")), noErrors: true},
		{name: "the rule trigger is checked for Antigravity",
			setup: recordTools("Claude Code, Antigravity", goRule("")), want: []finding{errorWith("go.md: no trigger")}},
		{name: "a .codex folder that the line does not name is a warning",
			setup: recordTools("Claude Code", func(t *testing.T, root string) { mkdir(t, root, ".codex") }),
			want:  []finding{warnWith(".codex exists, but Agent tools does not name Codex")}, noErrors: true},
		{name: "an unknown tool is a warning", setup: recordTools("Claude Code, Zed, Gemini CLI", nil),
			want: []finding{warnWith("Agent tools names Gemini CLI, Zed, which the kit does not know")}, noErrors: true},
		{name: "a CLAUDE.md that links to AGENTS.md is fine",
			setup: func(t *testing.T, root string) {
				remove(t, root, "CLAUDE.md")
				symlink(t, "AGENTS.md", root, "CLAUDE.md")
			},
			want: []finding{{"ok", []string{"CLAUDE.md links to AGENTS.md"}}}, noErrors: true},
		{name: "a CLAUDE.md without the import is an error",
			setup: func(t *testing.T, root string) { put(t, root, "CLAUDE.md", "# Notes\n") },
			want:  []finding{errorWith("does not import AGENTS.md")}},
		{name: "a .claude/rules that is not the link is an error",
			setup: func(t *testing.T, root string) {
				remove(t, root, ".claude/rules")
				put(t, root, ".claude/rules/x.md", "x")
			},
			want: []finding{errorWith(".claude/rules is not a link")}},
	})
}

func TestTheFilesOfEachToolShowItWithoutAToolsLine(t *testing.T) {
	root := newProject(t)
	put(t, root, "GEMINI.md", "@AGENTS.md\n")
	if err := os.Mkdir(filepath.Join(root, ".codex"), 0o755); err != nil {
		t.Fatal(err)
	}
	c := &checker{root: root, layout: shared, doc: parseDoc("")}
	tools, recorded := c.agentTools()
	if recorded || len(tools) != 3 || tools[0] != antigravity || tools[1] != claudeCode || tools[2] != codex {
		t.Fatalf("tools %v, recorded %v; want Antigravity, Claude Code and Codex from their files", tools, recorded)
	}
}

func TestTheDoctorChecksThatGitIgnoresHandoff(t *testing.T) {
	runDoctorCases(t, []doctorCase{
		{name: "HANDOFF.md that git does not ignore is reported",
			setup: func(t *testing.T, root string) { put(t, root, ".gitignore", "") },
			want:  []finding{errorWith("HANDOFF.md is not ignored")}},
		{name: "HANDOFF.md ignored only by the local exclude is an error",
			setup: func(t *testing.T, root string) {
				put(t, root, ".gitignore", "")
				put(t, root, ".git/info/exclude", "HANDOFF.md\n")
			},
			want: []finding{errorWith("HANDOFF.md is ignored only by")}},
	})
}
