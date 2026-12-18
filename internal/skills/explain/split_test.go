package explain

import (
	"strings"
	"testing"
)

func TestCheckSplitReportsEachLostItem(t *testing.T) {
	long := strings.Repeat("é", 250)
	cases := []struct {
		name                string
		original, main, ref string
		code                int
		out                 string
	}{
		{"a lost list item is reported", "## Rules\n\n1. Keep A.\n2. Keep B.\n| X | Y |\n", "## Rules\n\n1. Keep A.\n", "| X | Y |\n", 1,
			lines("missing: Keep B.")},
		{"moved items are not lost", "- A\n- B\n", "- A\n", "- B\n", 0, ""},
		{"a list item keeps its continuation lines", "- one\n  two\n* three\n", "- one\n", "* three\n", 1,
			lines("missing: one two")},
		{"a table divider and code blocks are no items", "| A |\n|---|:-:|\n```\n- code\n```\n", "| A |\n", "", 0, ""},
		{"a changed table row is lost", "| A | 1 |\n", "| A | 2 |\n", "", 1, lines("missing: | A | 1 |")},
		{"a long item is cut at 200 characters", "- " + long + "\n", "", "", 1, lines("missing: " + long[:400])},
		{"CRLF lines are the same items", "- A\r\n- B\r\n", "- A\n- B\n", "", 0, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			newProject(t, map[string]string{"orig.md": c.original, "main.md": c.main, "ref.md": c.ref})
			expectRun(t, c.code, c.out, "check-split", "orig.md", "main.md", "ref.md")
		})
	}
}

func TestCheckSplitNeedsTwoReadablePages(t *testing.T) {
	newProject(t, map[string]string{"orig.md": "- A\n"})
	for _, args := range [][]string{{"orig.md"}, {"orig.md", "gone.md"}} {
		if code, _, _ := run(append([]string{"check-split"}, args...)...); code != 2 {
			t.Fatalf("%v: code %d, want 2", args, code)
		}
	}
}

func TestDocsFolderIsTheFirstUsualFolderThatExists(t *testing.T) {
	newProject(t, nil)
	expectRun(t, 0, "docs\n", "docs-folder")
	newProject(t, map[string]string{"doc/a.md": "", "documentation/b.md": ""})
	expectRun(t, 0, "doc\n", "docs-folder")
	expectRun(t, 0, "handbook\n", "docs-folder", "--docs", "./handbook/")
}

func TestExplainNeedsAKnownSubcommand(t *testing.T) {
	for _, args := range [][]string{nil, {"nope"}} {
		if code, _, errOut := run(args...); code != 2 || !strings.Contains(errOut, "check-links") {
			t.Fatalf("%v: code %d, stderr %q", args, code, errOut)
		}
	}
}
