package doctor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// drift makes the kit block when-to-ask, a project section and the testing rule differ from the kit.
func drift(t *testing.T, root string) {
	edit(t, root, "AGENTS.md", "Cost, secrets,", "Cost,")
	edit(t, root, "AGENTS.md", "A small sample service.", "A small sample service, changed by its team.")
	put(t, root, ".agents/rules/testing.md", "# Old testing rules\n")
}

func kitRule(t *testing.T, name string) string {
	return read(t, filepath.Join(kit, "templates", "rules", name))
}

// outsideFile writes a file in a folder outside the project and returns its path.
func outsideFile(t *testing.T, name, text string) string {
	dir := resolve(t.TempDir())
	put(t, dir, name, text)
	return filepath.Join(dir, name)
}

type syncCase struct {
	name  string
	setup func(t *testing.T, root string)
	args  []string
	code  int
	has   []string // parts of the output
	lacks []string
	check func(t *testing.T, root string) // the files after the run
}

func runSyncCases(t *testing.T, cases []syncCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := newProject(t)
			if tc.setup != nil {
				tc.setup(t, root)
			}
			code, out := syncCmd(root, tc.args...)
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
			if tc.check != nil {
				tc.check(t, root)
			}
		})
	}
}

func contains(t *testing.T, root, name, part string, want bool) {
	t.Helper()
	if strings.Contains(get(t, root, name), part) != want {
		t.Errorf("%s: want %q there: %v", name, part, want)
	}
}

func TestSyncComparesAndWritesTheKitCopies(t *testing.T) {
	runSyncCases(t, []syncCase{
		{name: "a project equal to the kit exits 0", has: []string{"nothing to update"}},
		{name: "check shows the diff and changes nothing", setup: drift, args: []string{"--check"}, code: 1,
			has: []string{"differs: AGENTS.md kit block when-to-ask", "+- Cost, secrets,", "differs: .agents/rules/testing.md"},
			check: func(t *testing.T, root string) {
				contains(t, root, "AGENTS.md", "Cost, secrets,", false)
				if get(t, root, ".agents/rules/testing.md") != "# Old testing rules\n" {
					t.Error("check wrote the rule")
				}
			}},
		{name: "apply updates the kit block and the rule and keeps the project sections", setup: drift, args: []string{"--apply"},
			has: []string{"updated: AGENTS.md kit block when-to-ask", "updated: .agents/rules/testing.md"},
			check: func(t *testing.T, root string) {
				contains(t, root, "AGENTS.md", "Cost, secrets,", true)
				contains(t, root, "AGENTS.md", "A small sample service, changed by its team.", true)
				if get(t, root, ".agents/rules/testing.md") != kitRule(t, "testing.md") {
					t.Error("the rule is not the kit's")
				}
			}},
		{name: "apply adds a missing generic rule", args: []string{"--apply"},
			setup: func(t *testing.T, root string) { remove(t, root, ".agents/rules/writing.md") },
			has:   []string{"added: .agents/rules/writing.md"},
			check: func(t *testing.T, root string) { contains(t, root, ".agents/rules/writing.md", "", true) }},
		{name: "a missing kit block is reported and not placed", args: []string{"--apply"}, code: 1,
			setup: func(t *testing.T, root string) {
				text := get(t, root, "AGENTS.md")
				put(t, root, "AGENTS.md", text[:strings.Index(text, "<!-- nudge:begin handoff")])
			},
			has:   []string{"missing: AGENTS.md kit block handoff"},
			check: func(t *testing.T, root string) { contains(t, root, "AGENTS.md", "nudge:begin handoff", false) }},
		{name: "check reports a missing kit block with its text", args: []string{"--check"}, code: 1,
			setup: func(t *testing.T, root string) {
				text := get(t, root, "AGENTS.md")
				put(t, root, "AGENTS.md", text[:strings.Index(text, "<!-- nudge:begin handoff")])
			},
			has: []string{"missing: AGENTS.md kit block handoff; place it in the file by hand:\n<!-- nudge:begin handoff v1 -->"}},
		{name: "apply updates the block of an MCP server that the project has", args: []string{"--apply"},
			setup: withTools(func(t *testing.T) string {
				return strings.Replace(toolBlock(t, "tools-git"), "commits included", "commits excluded", 1)
			}),
			has:   []string{"updated: AGENTS.md kit block tools-git"},
			check: func(t *testing.T, root string) { contains(t, root, "AGENTS.md", "commits included", true) }},
		{name: "a second path is a usage error", args: []string{"other"}, code: 2, has: []string{"too many arguments"}},
		{name: "check and apply together are a usage error", args: []string{"--check", "--apply"}, code: 2,
			has: []string{"--check and --apply exclude each other"}},
		{name: "a project without nudge is a usage error", code: 2,
			setup: func(t *testing.T, root string) { remove(t, root, "AGENTS.md") }, has: []string{"no nudge files"}},
	})
}

func TestSyncKeepsTheLineEndsAndOtherBytes(t *testing.T) {
	runSyncCases(t, []syncCase{
		{name: "apply keeps CRLF line ends", args: []string{"--apply"},
			setup: func(t *testing.T, root string) {
				edit(t, root, "AGENTS.md", "Cost, secrets,", "Cost,")
				put(t, root, "AGENTS.md", strings.ReplaceAll(get(t, root, "AGENTS.md"), "\n", "\r\n"))
			},
			check: func(t *testing.T, root string) {
				data := get(t, root, "AGENTS.md")
				if !strings.Contains(data, "Cost, secrets,") || strings.Count(data, "\n") != strings.Count(data, "\r\n") {
					t.Error("want the kit text with CRLF line ends")
				}
			}},
		{name: "apply changes only the bytes of the block", args: []string{"--apply"},
			setup: func(t *testing.T, root string) {
				clean := strings.Replace(get(t, root, "AGENTS.md"), "A small sample service.\n", "A small sample service.\r\n", 1)
				put(t, root, "clean", clean)
				put(t, root, "AGENTS.md", strings.Replace(clean, "Cost, secrets,", "Cost,", 1))
			},
			check: func(t *testing.T, root string) {
				if get(t, root, "AGENTS.md") != get(t, root, "clean") {
					t.Error("apply changed bytes outside the block")
				}
			}},
		{name: "a marker with trailing space is a marker", args: []string{"--apply"},
			setup: func(t *testing.T, root string) {
				put(t, root, "clean", get(t, root, "AGENTS.md"))
				edit(t, root, "AGENTS.md", "<!-- nudge:begin handoff v1 -->", "<!-- nudge:begin handoff v1 --> ")
			},
			check: func(t *testing.T, root string) {
				if get(t, root, "AGENTS.md") != get(t, root, "clean") {
					t.Error("want the clean file back")
				}
			}},
		{name: "apply keeps the CRLF line ends of a rule", args: []string{"--apply"},
			setup: func(t *testing.T, root string) { put(t, root, ".agents/rules/testing.md", "# Old testing rules\r\n") },
			check: func(t *testing.T, root string) {
				if get(t, root, ".agents/rules/testing.md") != strings.ReplaceAll(kitRule(t, "testing.md"), "\n", "\r\n") {
					t.Error("want the kit rule with CRLF line ends")
				}
			}},
	})
}

func TestSyncWritesNothingThatItCannotWriteSafely(t *testing.T) {
	runSyncCases(t, []syncCase{
		{name: "an AGENTS.md without kit blocks is not a nudge project", args: []string{"--apply"}, code: 2,
			setup: func(t *testing.T, root string) {
				put(t, root, "AGENTS.md", "# Mine\nhello\n")
				remove(t, root, ".agents/rules/writing.md")
			},
			has: []string{"no nudge files"},
			check: func(t *testing.T, root string) {
				contains(t, root, "AGENTS.md", "# Mine\nhello\n", true)
				if _, err := os.Stat(filepath.Join(root, ".agents", "rules", "writing.md")); err == nil {
					t.Error("sync added a rule")
				}
			}},
		{name: "apply leaves a kit block example in a code fence", args: []string{"--apply"},
			setup: func(t *testing.T, root string) {
				example := strings.Replace(handoffBlock(t, root), "Read `HANDOFF.md`", "Skip `HANDOFF.md`", 1)
				edit(t, root, "AGENTS.md", "## Conventions\n", "## Conventions\n\nExample:\n```\n"+example+"```\n")
				edit(t, root, "AGENTS.md", "Cost, secrets,", "Cost,")
			},
			check: func(t *testing.T, root string) {
				contains(t, root, "AGENTS.md", "Skip `HANDOFF.md`", true)
				contains(t, root, "AGENTS.md", "Cost, secrets,", true)
			}},
		{name: "a duplicate kit block is reported and not applied", args: []string{"--apply"}, code: 1,
			setup: func(t *testing.T, root string) {
				copied := strings.Replace(handoffBlock(t, root), "Read `HANDOFF.md`", "Skip `HANDOFF.md`", 1)
				put(t, root, "AGENTS.md", get(t, root, "AGENTS.md")+"\n"+copied)
				put(t, root, "before", get(t, root, "AGENTS.md"))
			},
			has: []string{"kit block handoff appears 2 times", "wrote nothing"},
			check: func(t *testing.T, root string) {
				if get(t, root, "AGENTS.md") != get(t, root, "before") {
					t.Error("sync wrote AGENTS.md")
				}
			}},
		{name: "apply does not write through a linked rule", args: []string{"--apply"}, code: 1,
			setup: func(t *testing.T, root string) {
				target := outsideFile(t, "testing.md", "# Somebody else's file\n")
				put(t, root, "target", target)
				remove(t, root, ".agents/rules/testing.md")
				symlink(t, target, root, ".agents/rules/testing.md")
			},
			has: []string{"skipped: .agents/rules/testing.md"},
			check: func(t *testing.T, root string) {
				if read(t, get(t, root, "target")) != "# Somebody else's file\n" {
					t.Error("sync wrote through the link")
				}
			}},
		{name: "apply does not write through a linked instruction file", args: []string{"--apply"}, code: 1,
			setup: func(t *testing.T, root string) {
				target := outsideFile(t, "AGENTS.md", strings.Replace(get(t, root, "AGENTS.md"), "Cost, secrets,", "Cost,", 1))
				put(t, root, "target", target)
				remove(t, root, "AGENTS.md")
				symlink(t, target, root, "AGENTS.md")
			},
			has: []string{"skipped: AGENTS.md"},
			check: func(t *testing.T, root string) {
				if strings.Contains(read(t, get(t, root, "target")), "Cost, secrets,") {
					t.Error("sync wrote through the link")
				}
			}},
		{name: "a file that is not UTF-8 is an error and stays unchanged", args: []string{"--apply"}, code: 2,
			setup: func(t *testing.T, root string) {
				edit(t, root, "AGENTS.md", "Cost, secrets,", "Cost,")
				edit(t, root, "AGENTS.md", "A small sample service.", "A small sample service \xff.")
			},
			has:   []string{"not UTF-8"},
			check: func(t *testing.T, root string) { contains(t, root, "AGENTS.md", "service \xff.", true) }},
	})
}

func TestSyncOfAClaudeOnlyProjectWritesItsOwnFiles(t *testing.T) {
	runSyncCases(t, []syncCase{
		{name: "a foreign AGENTS.md does not hide the Claude-only layout", args: []string{"--apply"},
			setup: asClaudeOnly(func(t *testing.T, root string) {
				put(t, root, "AGENTS.md", "# other tool\n")
				edit(t, root, "CLAUDE.md", "Cost, secrets,", "Cost,")
			}),
			check: func(t *testing.T, root string) {
				contains(t, root, "CLAUDE.md", "Cost, secrets,", true)
				if get(t, root, "AGENTS.md") != "# other tool\n" || exists(filepath.Join(root, ".agents", "rules")) {
					t.Error("sync touched the other tool's files")
				}
			}},
		{name: "apply updates CLAUDE.md and the Claude rules", args: []string{"--apply"},
			setup: asClaudeOnly(func(t *testing.T, root string) {
				edit(t, root, "CLAUDE.md", "Cost, secrets,", "Cost,")
				put(t, root, ".claude/rules/testing.md", "# Old\n")
			}),
			has: []string{"updated: .claude/rules/testing.md"},
			check: func(t *testing.T, root string) {
				contains(t, root, "CLAUDE.md", "Cost, secrets,", true)
				if exists(filepath.Join(root, "AGENTS.md")) || exists(filepath.Join(root, ".agents")) {
					t.Error("sync wrote shared-layout files")
				}
			}},
	})
}
