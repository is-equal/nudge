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
			want:  []finding{warnWith("lacks Edit(**/.env), Read(!**/.env.example), Edit(!**/.env.example) for the secret files of nudge.yaml")}},
		{name: "secret files and no settings file",
			setup: func(t *testing.T, root string) { put(t, root, "nudge.yaml", nudgeYAML) },
			want:  []finding{warnWith("lacks Read(**/.env)")}},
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

func settingsFor(secrets, deny string) func(t *testing.T, root string) {
	return func(t *testing.T, root string) {
		put(t, root, "nudge.yaml", "secret_files:\n"+secrets)
		put(t, root, ".claude/settings.json", `{"permissions": {"deny": [`+deny+`]}}`)
	}
}

func TestTheDoctorTakesEachFormOfARuleThatClaudeCodeReadsAlike(t *testing.T) {
	runDoctorCases(t, []doctorCase{
		{name: "an exception written with **/ is the exception of nudge.yaml",
			setup: settings(`"Read(**/.env)", "Edit(**/.env)", "Read(!**/.env.example)", "Edit(!**/.env.example)"`),
			want:  []finding{{"ok", []string{"covers the secret files"}}}, noWarns: true},
		{name: "a folder written with /** or **/ is the folder of nudge.yaml",
			setup: settingsFor("  - secrets/\n", `"Read(secrets/**)", "Edit(**/secrets/**)"`),
			want:  []finding{{"ok", []string{"covers the secret files"}}}, noWarns: true},
		{name: "a deny rule at any depth covers a pattern with a folder",
			setup: settingsFor("  - .claude/local/accounts.md\n", `"Read(**/accounts.md)", "Edit(**/accounts.md)"`),
			want:  []finding{{"ok", []string{"covers the secret files"}}}, noWarns: true},
		{name: "an exception at any depth opens more files than nudge.yaml",
			setup: settingsFor("  - \"*.p12\"\n  - \"!app/test/localhost.p12\"\n",
				`"Read(*.p12)", "Edit(*.p12)", "Read(!**/test/localhost.p12)", "Edit(!app/test/localhost.p12)"`),
			want: []finding{warnWith("permissions.deny opens more files than nudge.yaml: Read(!**/test/localhost.p12) for !app/test/localhost.p12; write the exception as nudge.yaml has it")}},
	})
}

// The patterns and forms of the sandbox test of 2026-12-19, on macOS and in the Linux VM of
// Docker Sandboxes: with these forms the sandbox blocked each secret file at its depth for the
// shell, and allowRead opened the exceptions again.
func TestEachSecretPatternGetsTheRuleThatTheSandboxReadsAlike(t *testing.T) {
	for pattern, want := range map[string][2]string{
		".env":                             {"**/.env", ""},
		".env.*":                           {"**/.env.*", ""},
		"!.env.example":                    {"!**/.env.example", "./**/.env.example"},
		"*.tfvars":                         {"**/*.tfvars", ""},
		"!infra/prod/releases.auto.tfvars": {"!infra/prod/releases.auto.tfvars", "./infra/prod/releases.auto.tfvars"},
		"secretsdir/":                      {"**/secretsdir/**", ""},
		"config/*.key":                     {"config/*.key", ""},
		"/build/out.key":                   {"build/out.key", ""},
		".claude/local/accounts.md":        {".claude/local/accounts.md", ""},
		"a/b/":                             {"a/b/**", ""},
		"**/id_rsa":                        {"**/id_rsa", ""},
	} {
		if got := ClaudeRule(pattern); got != want[0] {
			t.Errorf("%s: rule %q, want %q", pattern, got, want[0])
		}
		got, ok := SandboxAllowRead(pattern)
		if ok != (want[1] != "") || got != want[1] {
			t.Errorf("%s: allowRead %q, want %q", pattern, got, want[1])
		}
	}
}

func sandboxSettings(deny, allowRead string) func(t *testing.T, root string) {
	return func(t *testing.T, root string) {
		put(t, root, "nudge.yaml", nudgeYAML)
		put(t, root, ".claude/settings.json", `{"permissions": {"deny": [`+deny+`]}, "sandbox": {"enabled": true, "filesystem": {"allowRead": [`+allowRead+`]}}}`)
	}
}

func TestWithTheSandboxOnTheDoctorChecksTheShellFormsAndTheExceptions(t *testing.T) {
	translated := `"Read(**/.env)", "Edit(**/.env)", "Read(!**/.env.example)", "Edit(!**/.env.example)"`
	runDoctorCases(t, []doctorCase{
		{name: "the translated rules and the allowRead of the exception",
			setup: sandboxSettings(translated, `"./**/.env.example"`),
			want:  []finding{{"ok", []string{"covers the secret files"}}}, noWarns: true},
		{name: "a rule that the sandbox reads at the root only",
			setup: sandboxSettings(fullDeny, `"./**/.env.example"`),
			want:  []finding{warnWith("the sandbox blocks less for the shell than nudge.yaml says; write Read(.env) as Read(**/.env), Edit(.env) as Edit(**/.env)")}},
		{name: "an exception without its allowRead",
			setup: sandboxSettings(translated, ``),
			want:  []finding{warnWith("the sandbox ignores the exceptions of permissions.deny; add ./**/.env.example to sandbox.filesystem.allowRead")}},
		{name: "without the sandbox the copied forms still pass",
			setup: settings(fullDeny),
			want:  []finding{{"ok", []string{"covers the secret files"}}}, noWarns: true},
	})
}
