package doctor

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

const releaseSkill = "---\nname: release\ndescription: Cuts a release.\n---\n"

func TestTheDoctorChecksTheSkillsOfTheProject(t *testing.T) {
	runDoctorCases(t, []doctorCase{
		{name: "a skill that breaks the spec is an error",
			setup: func(t *testing.T, root string) {
				put(t, root, ".agents/skills/release/SKILL.md", "---\nname: Release\ndescription: Cuts a release.\n---\n")
			},
			want: []finding{errorWith(".agents/skills/release: name \"Release\": 1-64 of a-z")}},
		{name: "a skill without frontmatter or SKILL.md is an error",
			setup: func(t *testing.T, root string) {
				put(t, root, ".agents/skills/plain/SKILL.md", "# no frontmatter\n")
				put(t, root, ".agents/skills/empty/notes.md", "x")
			},
			want: []finding{errorWith(".agents/skills/plain: no YAML frontmatter"), errorWith(".agents/skills/empty: no SKILL.md")}},
		{name: "a skill with a long description, bad metadata and a missing file is an error",
			setup: func(t *testing.T, root string) {
				put(t, root, ".agents/skills/meta/SKILL.md", "---\nname: meta\ndescription: "+strings.Repeat("é", 1025)+
					"\nmetadata: x\n---\nSee [a](ref/a.md) and [b](https://x.y).\n")
			},
			want: []finding{errorWith("meta: description: 1-1024 characters"), errorWith("meta: metadata: a map"),
				errorWith("meta: missing file ref/a.md")}, errors: 3},
		{name: "a skill with a tool-only field is a warning",
			setup: func(t *testing.T, root string) {
				put(t, root, ".claude/skills/release/SKILL.md", "---\nname: release\ndescription: Cuts a release.\n"+
					"disable-model-invocation: true\nallowed-tools: Bash\n---\nrun !`date`\n")
			},
			want: []finding{warnWith("field disable-model-invocation is not in the Agent Skills spec"),
				warnWith("sets allowed-tools"), warnWith("runs a shell command when it loads")}, noErrors: true},
		{name: "a Claude skill folder without a matching agents skill is a warning",
			setup: func(t *testing.T, root string) { put(t, root, ".claude/skills/release/SKILL.md", releaseSkill) },
			want:  []finding{warnWith("keep skills in .agents/skills")}, noErrors: true},
	})
}

// withReleaseSkill adds the skill .agents/skills/release, then runs setup.
func withReleaseSkill(setup func(t *testing.T, root string)) func(t *testing.T, root string) {
	return func(t *testing.T, root string) {
		put(t, root, ".agents/skills/release/SKILL.md", releaseSkill)
		if setup != nil {
			setup(t, root)
		}
	}
}

func TestTheDoctorChecksTheClaudeLinkOfEachSkill(t *testing.T) {
	runDoctorCases(t, []doctorCase{
		{name: "a missing skill link is a warning with the command", setup: withReleaseSkill(nil),
			want: []finding{warnWith("ln -s ../../.agents/skills/release .claude/skills/release")}, noErrors: true},
		{name: "a skill link to the agents skill is fine",
			setup: withReleaseSkill(func(t *testing.T, root string) {
				mkdir(t, root, ".claude/skills")
				symlink(t, "../../.agents/skills/release", root, ".claude/skills/release")
			}),
			want: []finding{{"ok", []string{".claude/skills/release links to .agents/skills/release"}}}, noErrors: true, noWarns: true},
		{name: "a copied skill folder is an error",
			setup: withReleaseSkill(func(t *testing.T, root string) {
				copyTree(t, filepath.Join(root, ".agents", "skills"), filepath.Join(root, ".claude", "skills"))
			}),
			want: []finding{errorWith(".claude/skills/release is a copy")}},
		{name: "a skill link to another folder is an error",
			setup: withReleaseSkill(func(t *testing.T, root string) {
				put(t, root, "other/release/SKILL.md", releaseSkill)
				mkdir(t, root, ".claude/skills")
				symlink(t, "../../other/release", root, ".claude/skills/release")
			}),
			want: []finding{errorWith("links to ../../other/release, not to .agents/skills/release")}},
		{name: "a link to the whole skills folder is a warning",
			setup: withReleaseSkill(func(t *testing.T, root string) { symlink(t, "../.agents/skills", root, ".claude/skills") }),
			want:  []finding{warnWith("prefer one link per skill")}, noErrors: true},
		{name: "a skill that git ignores needs no link",
			setup: withReleaseSkill(func(t *testing.T, root string) {
				put(t, root, ".gitignore", "HANDOFF.md\n.agents/skills/release/\n")
			}),
			want: []finding{{"note", []string{"skipped 1 skills that git ignores"}}}, noErrors: true, noWarns: true},
	})
}

func TestCheckKitSkillsPassesOnTheKitAndNamesEachProblem(t *testing.T) {
	var out bytes.Buffer
	if code := CheckKitSkills(kit, &out, &out); code != 0 {
		t.Fatalf("the kit's skills: exit %d\n%s", code, out.String())
	}
	fake := t.TempDir()
	put(t, fake, "skills/Bad/SKILL.md", "---\nname: bad\ndescription: x\n---\n[m](missing.md)\n")
	put(t, fake, "skills/ok/SKILL.md", "---\nname: ok\ndescription: fine\nfoo: 1\n---\n")
	out.Reset()
	if code := CheckKitSkills(fake, &out, &out); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	want := "skills/Bad: name \"bad\" differs from the folder name\nskills/Bad: missing file missing.md\n" +
		"skills/ok: field foo is not in the Agent Skills spec; only some tools read it\n"
	if out.String() != want {
		t.Fatalf("got:\n%s\nwant:\n%s", out.String(), want)
	}
}
