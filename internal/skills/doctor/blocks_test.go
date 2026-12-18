package doctor

import (
	"strings"
	"testing"
)

func TestTheDoctorComparesTheKitBlocksWithTheKitTemplate(t *testing.T) {
	runDoctorCases(t, []doctorCase{
		{name: "a project set up like the template is clean", noErrors: true, noWarns: true},
		{name: "a drifted kit block is an error",
			setup: func(t *testing.T, root string) {
				edit(t, root, "AGENTS.md", "Cost, secrets,", "Cost, secrets, pushes,")
			},
			want: []finding{errorWith("kit block when-to-ask differs")}},
		{name: "an older kit block version is an error",
			setup: func(t *testing.T, root string) {
				edit(t, root, "AGENTS.md", "nudge:begin handoff v1", "nudge:begin handoff v0")
			},
			want: []finding{errorWith("kit block handoff is v0, the kit has v1")}},
		{name: "a missing kit block is an error",
			setup: func(t *testing.T, root string) {
				text := get(t, root, "AGENTS.md")
				put(t, root, "AGENTS.md", text[:strings.Index(text, "<!-- nudge:begin handoff")])
			},
			want: []finding{errorWith("kit block handoff is missing")}},
		{name: "a block without its end marker is an error",
			setup: func(t *testing.T, root string) { edit(t, root, "AGENTS.md", "<!-- nudge:end handoff -->", "") },
			want:  []finding{errorWith("handoff has no end marker")}},
		{name: "a duplicate kit block is an error",
			setup: func(t *testing.T, root string) {
				copied := strings.Replace(handoffBlock(t, root), "Read `HANDOFF.md`", "Skip `HANDOFF.md`", 1)
				put(t, root, "AGENTS.md", get(t, root, "AGENTS.md")+"\n"+copied)
			},
			want: []finding{errorWith("kit block handoff appears 2 times")}},
		{name: "a kit block example in a code fence is ignored",
			setup: func(t *testing.T, root string) {
				example := strings.Replace(handoffBlock(t, root), "Read `HANDOFF.md`", "Skip `HANDOFF.md`", 1)
				edit(t, root, "AGENTS.md", "## Conventions\n", "## Conventions\n\nExample:\n```\n"+example+"```\n")
			},
			noErrors: true},
		{name: "a marker with trailing space is a marker",
			setup: func(t *testing.T, root string) {
				edit(t, root, "AGENTS.md", "<!-- nudge:begin handoff v1 -->", "<!-- nudge:begin handoff v1 --> ")
				edit(t, root, "AGENTS.md", "<!-- nudge:end handoff -->", "<!-- nudge:end handoff -->\t")
			},
			want: []finding{errorWith("kit block handoff differs from the kit")}, errors: 1},
		{name: "a block that the kit does not have is a warning",
			setup: func(t *testing.T, root string) {
				edit(t, root, "AGENTS.md", "## Conventions\n", "## Conventions\n<!-- nudge:begin mine v3 -->\nx\n<!-- nudge:end mine -->\n")
			},
			want: []finding{warnWith("block mine is not in the kit template")}, noErrors: true},
		{name: "a CRLF AGENTS.md is read like LF",
			setup: func(t *testing.T, root string) {
				put(t, root, "AGENTS.md", strings.ReplaceAll(get(t, root, "AGENTS.md"), "\n", "\r\n"))
			},
			noErrors: true},
	})
}

func TestTheDoctorChecksTheProjectSectionsAndTheChecks(t *testing.T) {
	runDoctorCases(t, []doctorCase{
		{name: "a check command that does not exist is an error",
			setup: func(t *testing.T, root string) {
				edit(t, root, "AGENTS.md", "- `make test`", "- `make lint`\n- `scripts/check.sh`")
			},
			want: []finding{errorWith("no target lint"), errorWith("`scripts/check.sh` does not exist")}},
		{name: "a make target on a shared line is found",
			setup:    func(t *testing.T, root string) { put(t, root, "Makefile", "test lint: deps\n\tgo test ./...\n") },
			noErrors: true},
		{name: "a missing npm script is an error",
			setup: func(t *testing.T, root string) {
				put(t, root, "package.json", `{"scripts": {"test": "vitest"}}`)
				edit(t, root, "AGENTS.md", "- `make test`", "- `npm test`\n- `npm run lint`")
			},
			want: []finding{errorWith("no script lint")}, errors: 1},
		{name: "a missing section is an error and an empty one a warning",
			setup: func(t *testing.T, root string) {
				edit(t, root, "AGENTS.md", "## Project\n", "## Projects\n")
				edit(t, root, "AGENTS.md", "- Conventional Commits.", "<!-- only guidance -->")
			},
			want: []finding{errorWith(`section "## Project" is missing`), warnWith(`section "## Conventions" is empty`)}},
		{name: "a broken link is an error",
			setup: func(t *testing.T, root string) {
				edit(t, root, "AGENTS.md", "## Conventions\n", "## Conventions\n\nSee [the guide](docs/guide.md), [w](https://x.y) and [m](Makefile#top).\n")
			},
			want: []finding{errorWith("broken link docs/guide.md")}, errors: 1},
		{name: "a long file and the terms of one tool are warnings",
			setup: func(t *testing.T, root string) {
				edit(t, root, "AGENTS.md", "- Conventional Commits.", "- Use AskUserQuestion.\n"+strings.Repeat("filler\n", 200))
			},
			want:     []finding{warnWith("lines; Claude Code advises under 200"), warnWith("AskUserQuestion is a feature of one tool")},
			noErrors: true},
	})
}
