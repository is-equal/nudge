package explain

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckLinksReportsEachBrokenReference(t *testing.T) {
	guide := "# Guide\n\n## Install\n\n## Instalação rápida\n\n## Setup\n\n## Setup\n\n## What's new? (v2.0)\n\n" +
		"## `Code` <b>bold</b>\n\n### Install (old)\n\nReal\n====\n\n~~~\n## Fake\n~~~\n\n<a id=\"custom\"></a>\n"
	cases := []struct {
		name  string
		files map[string]string
		args  []string
		code  int
		out   string
	}{
		{"a link to a missing page is broken",
			map[string]string{"docs/index.md": "# Index\n\nSee [the guide](guide.md).\n"}, nil, 1,
			lines("docs/index.md:3: guide.md: missing file")},
		{"a link to a missing anchor is broken and a link to a heading is not",
			map[string]string{"docs/guide.md": guide, "docs/index.md": "See [it](guide.md#setup-9) and [ok](guide.md#install).\n"}, nil, 1,
			lines("docs/index.md:1: guide.md#setup-9: missing anchor")},
		{"anchors keep accents, number duplicates and drop punctuation, code marks and tags",
			map[string]string{"docs/guide.md": guide, "docs/index.md": "[a](guide.md#instalação-rápida) [b](guide.md#setup-1)\n" +
				"[c](guide.md#whats-new-v20) [d](guide.md#code-bold) [e](guide.md#instala%C3%A7%C3%A3o-r%C3%A1pida)\n" +
				"[f](guide.md#install-old) [g](guide.md#custom) [h](#index) [i](guide.md#setup-2)\n\n# Index\n"}, nil, 1,
			lines("docs/index.md:3: guide.md#setup-2: missing anchor")},
		{"a heading inside a fence is no anchor and a setext heading is one",
			map[string]string{"docs/guide.md": guide, "docs/index.md": "[a](guide.md#fake) [b](guide.md#real)\n"}, nil, 1,
			lines("docs/index.md:1: guide.md#fake: missing anchor")},
		{"links and paths inside code blocks are not checked",
			map[string]string{"docs/index.md": "```\n[a](gone.md) docs/gone.md\n```\n\n    docs/gone2.md\n\n`[b](gone3.md)`\n"}, nil, 0, ""},
		{"fences of an MDX page are not checked, also right after a JSX tag or in a list; the text and indented JSX are",
			map[string]string{"site/a.mdx": "<Equal>\n```bash\ncat notes.md\n~~~\n```\n</Equal>\n\nSee gone1.md\n\n- item\n  ~~~~md\n  ```\n  in.md\n  ~~~~\n\n<Tabs>\n\n    gone2.md\n\n</Tabs>\n" +
				"\n```x``` gone3.md\n"}, nil, 1,
			lines("site/a.mdx:8: gone1.md: missing path", "site/a.mdx:18: gone2.md: missing path", "site/a.mdx:22: gone3.md: missing path")},
		{"a link of an MDX page is a route of the site and not a file",
			map[string]string{"site/a.mdx": "[a](/reference/run/) [b](../gone.md) [c](#nope)\n"}, nil, 0, ""},
		{"a missing image, a reference link and its definition are broken; web links are not",
			map[string]string{"docs/index.md": "![a](img/a.svg) [b](https://x.org/a.md) [c](mailto:a@b.c)\n\n[d][r]\n\n[r]: gone.md\n"}, nil, 1,
			lines("docs/index.md:1: img/a.svg: missing file", "docs/index.md:3: gone.md: missing file", "docs/index.md:5: gone.md: missing path")},
		{"a link to a file outside the docs is checked as a file",
			map[string]string{"src/main.py": "", "docs/index.md": "[a](../src/main.py) [b](../src/gone.py)\n"}, nil, 1,
			lines("docs/index.md:1: ../src/gone.py: missing file")},
		{"every broken reference is listed with no exception",
			map[string]string{"db/V1__init.sql": "-- See docs/schema.md section \"Users\".\n",
				"docs/.nudge-docs.json": `{"links": {"known": [{"files": "db/V*.sql"}]}}`}, nil, 1,
			lines("db/V1__init.sql:1: docs/schema.md: missing path")},
		{"a quoted section must exist",
			map[string]string{"docs/guide.md": guide, "src/main.py": "# docs/guide.md section \"Install\"\n# docs/guide.md section \"Gone\"\n# docs/guide.md, \"Install\"\n"}, nil, 1,
			lines(`src/main.py:2: docs/guide.md section "Gone": missing section`)},
		{"a section name matches a heading with a note in parentheses",
			map[string]string{"docs/guide.md": guide, "src/main.py": "# docs/guide.md section \"install\"\n"}, nil, 0, ""},
		{"a quoted argument after a path is not a section",
			map[string]string{"docs/guide.md": guide, "src/main.py": "open(\"docs/guide.md\", \"r\")\nfiles = [\"docs/guide.md\", \"x\"]\n"}, nil, 0, ""},
		{"section words in another language are a flag",
			map[string]string{"docs/guide.md": guide, "src/main.py": "# docs/guide.md seção \"Sumiu\"\n"},
			[]string{"--section-words", "section", "--section-words", "seção"}, 1,
			lines(`src/main.py:1: docs/guide.md section "Sumiu": missing section`)},
		{"section words can be given with commas",
			map[string]string{"docs/guide.md": guide, "src/main.py": "# docs/guide.md seção \"Sumiu\"\n"},
			[]string{"--section-words=section,seção"}, 1,
			lines(`src/main.py:1: docs/guide.md section "Sumiu": missing section`)},
		{"a bare anchor must exist in the page",
			map[string]string{"docs/guide.md": guide, "README.md": "docs/guide.md#install and docs/guide.md#nada\n"}, nil, 1,
			lines("README.md:1: docs/guide.md#nada: missing anchor")},
		{"a bare name can mean any page of that name",
			map[string]string{"docs/a/page.md": "# One\n", "docs/b/page.md": "# Two\n", "src/c.py": "# page.md#two page.md#three\n"}, nil, 1,
			lines("src/c.py:1: page.md#three: missing anchor")},
		{"a bare path is also looked up in the roots",
			map[string]string{"handbook/area/page.md": "# Page\n", "src/c.py": "# area/page.md\n"},
			[]string{"--roots", "handbook"}, 0, ""},
		{"a bare name is looked up only in the names folders",
			map[string]string{"docs/page.md": "# Page\n", "other/note.md": "# Note\n", "src/c.py": "# note.md page.md\n"},
			[]string{"--names", "docs"}, 1, lines("src/c.py:1: note.md: missing path")},
		{"a longer extension is no path",
			map[string]string{"src/c.py": "# page.mdx guide.md.bak\n"}, nil, 0, ""},
		{"line numbers count CRLF lines",
			map[string]string{"docs/index.md": "# Index\r\n\r\n[a](gone.md)\r\n"}, nil, 1,
			lines("docs/index.md:3: gone.md: missing file")},
		{"the docs folder is found",
			map[string]string{"documentation/index.md": "See [the guide](guide.md).\n"}, nil, 1,
			lines("documentation/index.md:1: guide.md: missing file")},
		{"the docs folder is an argument",
			map[string]string{"handbook/index.md": "See [the guide](guide.md).\n"}, []string{"--docs", "handbook"}, 1,
			lines("handbook/index.md:1: guide.md: missing file")},
		{"an ignored file is not read",
			map[string]string{".gitignore": "build/\n", "build/out.md": "[a](gone.md)\n"}, nil, 0, ""},
		{"a path that a shell variable starts is built at run time and not checked",
			map[string]string{"scripts/copy.sh": "cp -R \"$dir\" \"$target/SKILL.md\"\ncp a \"${target}/SKILL.md\"\n"}, nil, 0, ""},
		{"a bare name can mean a rule file of either layout",
			map[string]string{".claude/rules/agent-instructions.md": "# Agent instructions\n\n## HANDOFF.md\n", "HANDOFF.md": "# Handoff\n",
				"CLAUDE.md": "Write it in the form of the rule file `agent-instructions.md`, section \"HANDOFF.md\".\n" +
					"See agent-instructions.md, \"Gone\".\n"}, nil, 1,
			lines(`CLAUDE.md:2: agent-instructions.md section "Gone": missing section`)},
		{"a bare name of an agent instruction file that the layout lacks is no reference, a link to it is",
			map[string]string{"CLAUDE.md": "# Project\n", ".claude/rules/a.md": "---\npaths:\n  - \"AGENTS.md\"\n---\n\nHow to write AGENTS.md, GEMINI.md and CLAUDE.md; [see](../../AGENTS.md).\n"}, nil, 1,
			lines(".claude/rules/a.md:6: ../../AGENTS.md: missing file")},
		{"an excluded file is not read and still counts as a target",
			map[string]string{"db/V1__init.sql": "-- See docs/schema.md section \"Users\".\n",
				"docs/index.md": "The first migration is [V1](../db/V1__init.sql); [gone](gone.md).\n"},
			[]string{"--exclude-path", "db/V*.sql"}, 1,
			lines("docs/index.md:1: gone.md: missing file")},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			newProject(t, c.files)
			_, errOut := expectRun(t, c.code, c.out, append([]string{"check-links"}, c.args...)...)
			if want := strings.Count(c.out, "\n"); errOut != fmt.Sprintf("%d broken\n", want) {
				t.Fatalf("stderr %q, want %d broken", errOut, want)
			}
		})
	}
}

func TestCheckLinksWithABaselineListsOnlyTheNewAndTheGoneReferences(t *testing.T) {
	p := newProject(t, map[string]string{"docs/index.md": "# Index\n\n[a](gone.md)\n\n[b](gone2.md)\n"})
	p.write("known.txt", "docs/index.md:9: gone.md: missing file\ndocs/old.md:1: x.md: missing file\n")
	_, errOut := expectRun(t, 1, lines("docs/index.md:5: gone2.md: missing file", "gone: docs/old.md:1: x.md: missing file"),
		"check-links", "--baseline", "known.txt")
	if errOut != "2 broken, 1 new, 1 gone\n" {
		t.Fatalf("stderr %q", errOut)
	}

	// The output of a run is the baseline of the next one. The run that writes it again leaves the
	// old file out, because without --baseline it is a text file like any other.
	out, _ := expectRun(t, 1, lines("docs/index.md:3: gone.md: missing file", "docs/index.md:5: gone2.md: missing file"),
		"check-links", "--exclude-path", "known.txt")
	p.write("known.txt", out)
	if _, errOut := expectRun(t, 0, "", "check-links", "--baseline", "known.txt"); errOut != "2 broken, 0 new, 0 gone\n" {
		t.Fatalf("stderr %q", errOut)
	}

	// A second reference with the text of a known one is new.
	p.write("docs/index.md", "# Index\n\n[a](gone.md)\n\n[b](gone2.md)\n\n[c](gone.md)\n")
	expectRun(t, 1, lines("docs/index.md:7: gone.md: missing file"), "check-links", "--baseline", "known.txt")

	if code, _, errOut := run("check-links", "--baseline", "missing.txt"); code != 2 || !strings.Contains(errOut, "missing.txt") {
		t.Fatalf("a baseline that is missing: code %d, stderr %q", code, errOut)
	}
}

func TestCheckLinksTakesAnAbsoluteDocsFolder(t *testing.T) {
	p := newProject(t, map[string]string{"docs/area/page.md": "# Page\n", "src/c.py": "# see page.md\n"})
	expectRun(t, 0, "", "check-links", "--docs", filepath.Join(p.dir, "docs"))
}

func TestCheckLinksNeedsAGitRepository(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(t.TempDir()))
	code, _, errOut := run("check-links")
	if code != 1 || !strings.Contains(errOut, "root of a git repository") {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
}

func TestCheckLinksRefusesAWrongUsage(t *testing.T) {
	newProject(t, nil)
	for _, args := range [][]string{{"--nope"}, {"extra"}, {"--docs"}, {"--exclude-path", ""}} {
		if code, _, errOut := run(append([]string{"check-links"}, args...)...); code != 2 || !strings.Contains(errOut, "usage:") {
			t.Fatalf("%v: code %d, stderr %q", args, code, errOut)
		}
	}
	if code, out, _ := run("check-links", "--help"); code != 0 || !strings.HasPrefix(out, "usage: nudge explain check-links") {
		t.Fatalf("--help: code %d, stdout %q", code, out)
	}
}
