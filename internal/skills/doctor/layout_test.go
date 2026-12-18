package doctor

import (
	"testing"
)

func TestTheNudgeMarkerShowsTheLayout(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, root string)
		want  *layout
	}{
		{"AGENTS.md means the shared layout", nil, &shared},
		{"CLAUDE.md with kit blocks means the Claude-only layout", makeClaudeOnly, &claudeOnly},
		{"AGENTS.md without kit blocks has no layout",
			func(t *testing.T, root string) { put(t, root, "AGENTS.md", "# Mine\nhello\n") }, nil},
		{"a Claude-only project with a foreign AGENTS.md is Claude-only",
			func(t *testing.T, root string) {
				makeClaudeOnly(t, root)
				put(t, root, "AGENTS.md", "# other tool\n")
			}, &claudeOnly},
		{"CLAUDE.md without kit blocks has no layout",
			func(t *testing.T, root string) { remove(t, root, "AGENTS.md") }, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := newProject(t)
			if tc.setup != nil {
				tc.setup(t, root)
			}
			got, _, _ := findLayout(root, readRaw)
			if (got == nil) != (tc.want == nil) || (got != nil && *got != *tc.want) {
				t.Fatalf("layout %v, want %v", got, tc.want)
			}
		})
	}
}

// asClaudeOnly turns the project Claude-only, then runs then.
func asClaudeOnly(then func(t *testing.T, root string)) func(t *testing.T, root string) {
	return func(t *testing.T, root string) {
		makeClaudeOnly(t, root)
		if then != nil {
			then(t, root)
		}
	}
}

func TestTheDoctorChecksAClaudeOnlyProjectInItsOwnFiles(t *testing.T) {
	runDoctorCases(t, []doctorCase{
		{name: "a project without nudge blocks needs the setup skill",
			setup: func(t *testing.T, root string) { remove(t, root, "AGENTS.md") },
			want:  []finding{errorWith("use the setup skill")}},
		{name: "a clean Claude-only project is clean", setup: asClaudeOnly(nil), noErrors: true, noWarns: true},
		{name: "a Claude-only project without a tools line skips the trigger checks",
			setup: asClaudeOnly(func(t *testing.T, root string) {
				put(t, root, ".claude/rules/go.md", "---\npaths:\n  - \"**/*.go\"\n---\n# Go\n")
				edit(t, root, "CLAUDE.md", "| Tests |", "| `**/*.go` | [go.md](.claude/rules/go.md) |\n| Tests |")
			}),
			noErrors: true},
		{name: "the drift of a Claude-only project names CLAUDE.md",
			setup: asClaudeOnly(func(t *testing.T, root string) {
				put(t, root, ".claude/rules/testing.md", get(t, root, ".claude/rules/testing.md")+"\nUse our staging database.\n")
				edit(t, root, "CLAUDE.md", "Cost, secrets,", "Cost,")
			}),
			want: []finding{errorWith("CLAUDE.md: kit block when-to-ask differs"), errorWith(".claude/rules/testing.md: differs from the kit")}},
		{name: "a Claude-only project that names another tool is an error",
			setup: asClaudeOnly(func(t *testing.T, root string) {
				edit(t, root, "CLAUDE.md", "A small sample service.", "A small sample service.\n\nAgent tools: Claude Code, Codex.")
			}),
			want: []finding{errorWith("Claude-only")}},
	})
}
