package doctor

import "testing"

const nudgeYAML = "secret_files:\n  - .env\n  - \"!.env.example\"\n"

func settings(deny string) func(t *testing.T, root string) {
	return func(t *testing.T, root string) {
		put(t, root, "nudge.yaml", nudgeYAML)
		put(t, root, ".claude/settings.json", `{"permissions": {"deny": [`+deny+`]}}`)
	}
}

const fullDeny = `"Read(.env)", "Edit(.env)", "Read(!.env.example)", "Edit(!.env.example)"`

func TestTheDoctorChecksTheDenyRulesOfClaudeCode(t *testing.T) {
	runDoctorCases(t, []doctorCase{
		{name: "each rule once and every secret pattern covered",
			setup: settings(fullDeny + `, "Edit", "Write"`),
			want:  []finding{{"ok", []string{"permissions.deny has each rule once"}}}, noWarns: true},
		{name: "a rule written twice",
			setup: settings(fullDeny + `, "Edit", "Read(.env)", "Edit"`),
			want:  []finding{warnWith("permissions.deny repeats Read(.env), Edit; keep each rule once")}},
		{name: "two forms of the same rule",
			setup: settings(fullDeny + `, "Read(**/.env)"`),
			want:  []finding{warnWith("repeats Read(.env) as Read(**/.env)")}},
		{name: "a secret pattern without its rules",
			setup: settings(`"Read(.env)"`),
			want:  []finding{warnWith("lacks Edit(.env), Read(!.env.example), Edit(!.env.example) for the secret files of nudge.yaml")}},
		{name: "secret files and no settings file",
			setup: func(t *testing.T, root string) { put(t, root, "nudge.yaml", nudgeYAML) },
			want:  []finding{warnWith("lacks Read(.env)")}},
		{name: "a broken nudge.yaml is an error",
			setup: func(t *testing.T, root string) { put(t, root, "nudge.yaml", "secret_files: [.env\n") },
			want:  []finding{errorWith("nudge.yaml:")}},
		{name: "a settings file that is not JSON is an error",
			setup: func(t *testing.T, root string) { put(t, root, ".claude/settings.json", "{") },
			want:  []finding{errorWith(".claude/settings.json:")}},
		{name: "a project without deny rules or secret files says nothing",
			setup: nil, noWarns: true},
	})
}
