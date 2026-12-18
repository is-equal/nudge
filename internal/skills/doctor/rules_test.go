package doctor

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestTheDoctorChecksTheRuleTableAndTheGenericRules(t *testing.T) {
	runDoctorCases(t, []doctorCase{
		{name: "a rule table that disagrees with the paths is reported",
			setup: func(t *testing.T, root string) { edit(t, root, "AGENTS.md", "`GEMINI.md`, ", "") },
			want:  []finding{errorWith("agent-instructions.md names")}},
		{name: "a rule file without a table row is reported",
			setup: func(t *testing.T, root string) {
				put(t, root, ".agents/rules/go.md", "---\npaths: \"**/*.go\"\n---\n# Go\n")
			},
			want: []finding{errorWith("no row for .agents/rules/go.md")}},
		{name: "a changed generic rule is an error",
			setup: func(t *testing.T, root string) {
				put(t, root, ".agents/rules/testing.md", get(t, root, ".agents/rules/testing.md")+"\nUse our staging database.\n")
			},
			want: []finding{errorWith("testing.md: differs from the kit")}},
		{name: "paths as a comma string match the table",
			setup: func(t *testing.T, root string) {
				put(t, root, ".agents/rules/web.md", "---\npaths: \"src/*.{ts,tsx}, package.json\"\ntrigger: model_decision\ndescription: Web rules.\n---\n# Web\n")
				edit(t, root, "AGENTS.md", "| Tests |", "| `src/*.{ts,tsx}`, `package.json` | [web.md](.agents/rules/web.md) |\n| Tests |")
			},
			noErrors: true},
		{name: "a project without a new kit rule gets a warning",
			setup: func(t *testing.T, root string) {
				remove(t, root, ".agents/rules/dependencies.md")
				edit(t, root, "AGENTS.md", "[dependencies.md](.agents/rules/dependencies.md)", "[security.md](.agents/rules/security.md)")
			},
			want: []finding{warnWith("dependencies.md: the kit rule is not in the project")}},
		{name: "a new kit rule without a table row is an error",
			setup: func(t *testing.T, root string) {
				for _, line := range strings.Split(get(t, root, "AGENTS.md"), "\n") {
					if strings.Contains(line, "rules/security.md") {
						edit(t, root, "AGENTS.md", line+"\n", "")
					}
				}
			},
			want: []finding{errorWith("Rule files has no row for .agents/rules/security.md")}},
	})
}

// goRule writes the rule .agents/rules/go.md with paths **/*.go and the given fields, and its row.
func goRule(fields string) func(t *testing.T, root string) {
	return func(t *testing.T, root string) {
		put(t, root, ".agents/rules/go.md", "---\npaths:\n  - \"**/*.go\"\n"+fields+"---\n# Go\n")
		edit(t, root, "AGENTS.md", "| Tests |", "| `**/*.go` | [go.md](.agents/rules/go.md) |\n| Tests |")
	}
}

func TestTheDoctorChecksTheRuleFrontmatterForAntigravity(t *testing.T) {
	runDoctorCases(t, []doctorCase{
		{name: "a rule without a trigger is an error", setup: goRule("description: Go rules.\n"),
			want: []finding{errorWith("go.md: no trigger")}},
		{name: "a rule with an unknown trigger is an error", setup: goRule("trigger: sometimes\ndescription: Go rules.\n"),
			want: []finding{errorWith(`go.md: trigger is "sometimes"`)}},
		{name: "a model_decision rule without a description is an error", setup: goRule("trigger: model_decision\n"),
			want: []finding{errorWith("go.md: trigger: model_decision needs a description")}},
		{name: "the glob trigger is a warning", setup: goRule("trigger: glob\ndescription: Go rules.\n"),
			want: []finding{warnWith("go.md: trigger: glob", "prefer model_decision")}, noErrors: true},
		{name: "an always_on rule without a description is a warning", setup: goRule("trigger: always_on\n"),
			want: []finding{warnWith("go.md: no description")}, noErrors: true},
		{name: "an unquoted description with a colon is a warning",
			setup: goRule("trigger: model_decision\ndescription: Go rules: errors and tests.\n"),
			want:  []finding{warnWith("go.md: line 5", "put the value in quotes")}, noErrors: true},
		{name: "a quoted description with a colon is fine",
			setup: goRule("trigger: model_decision\ndescription: \"Go rules: errors and tests.\"\n"), noErrors: true, noWarns: true},
		{name: "a folded description with a colon is a warning",
			setup: goRule("trigger: model_decision\ndescription: Go rules,\n  for example: errors.\n"),
			want:  []finding{warnWith("go.md: line 6", "put the value in quotes")}, noErrors: true},
		{name: "a frontmatter line without a key is an error",
			setup: goRule("trigger: model_decision\ndescription: Go rules.\njust text\n"),
			want:  []finding{errorWith("go.md: the frontmatter is not valid YAML")}},
		{name: "a frontmatter without its closing line is an error",
			setup: func(t *testing.T, root string) { put(t, root, ".agents/rules/open.md", "---\ntrigger: manual\n") },
			want:  []finding{errorWith("open.md: the frontmatter has no closing ---")}},
		{name: "a rule with a trigger and a description is fine",
			setup: goRule("trigger: model_decision\ndescription: Go rules.\n"), noErrors: true, noWarns: true},
	})
}

// The kit's own rules and template agree, so a project set up from them starts clean.
func TestTheTemplateHasARowWithThePathsOfEachKitRule(t *testing.T) {
	rows := map[string]string{}
	for _, row := range ruleTable(parseDoc(read(t, filepath.Join(kit, "templates", "AGENTS.md")))) {
		rows[filepath.Base(row.target)] = row.files
	}
	for _, rule := range mdFiles(filepath.Join(kit, "templates", "rules")) {
		name := filepath.Base(rule)
		files, ok := rows[name]
		if !ok {
			t.Errorf("%s has no row in the template", name)
			continue
		}
		fields, _, _ := frontmatter(read(t, rule))
		paths := slices.Sorted(slices.Values(rulePaths(fields)))
		if named := slices.Sorted(slices.Values(codeSpans(files))); len(paths) > 0 && !slices.Equal(named, paths) {
			t.Errorf("%s: the row names %v, the rule's paths: is %v", name, named, paths)
		}
	}
}

func TestEachKitRuleHasAKnownTriggerAndADescription(t *testing.T) {
	for _, rule := range mdFiles(filepath.Join(kit, "templates", "rules")) {
		data, err := os.ReadFile(rule)
		if err != nil {
			t.Fatal(err)
		}
		text := string(data)
		fields, problems, _ := frontmatter(text)
		if p := problems; len(p) > 0 {
			t.Errorf("%s: %v", filepath.Base(rule), p)
		}
		want := "always_on"
		if len(rulePaths(fields)) > 0 {
			want = "model_decision"
		}
		if fields["trigger"] != want || fields["description"] == "" || fields["description"] == nil {
			t.Errorf("%s: trigger %v, description %v; want trigger %s and a description", filepath.Base(rule),
				fields["trigger"], fields["description"], want)
		}
	}
}

func TestLinksInCodeAreNoLinks(t *testing.T) {
	text := "# T\n\n`[a](inline.md)`\n\n~~~\n[b](tilde.md)\n~~~\n\n    [c](indented.md)\n\n[d](real.md#part) ![e](img.svg) [f](https://x.dev) [g](mailto:a@b.c) [h](#here)\n"
	if got := strings.Join(links(text), " "); got != "real.md img.svg" {
		t.Fatalf("got %q", got)
	}
}
