package secretfiles

import "testing"

func TestThePatternsFollowGitignoreSyntax(t *testing.T) {
	r := Parse([]byte("secret_files:\n  - .env\n  - .env.*\n  - \"!.env.example\"\n  - secrets/\n  - config/*.key\n  - \"**/*.pem\"\n"))
	for path, want := range map[string]bool{
		".env":                 true,
		"app/.env":             true,
		"app/.ENV":             true,
		".env.local":           true,
		".env.example":         false,
		"app/.env.example":     false,
		"secrets/db/pass.txt":  true,
		"secrets":              true,
		"config/server.key":    true,
		"config/deep/a.key":    false,
		"a/b/c.pem":            true,
		"src/main.go":          false,
		"environment.go":       false,
		"docs/secrets.md":      false,
		"./.env":               true,
		"app/.env.local/x.txt": true,
	} {
		if got := r.Match(path); got != want {
			t.Errorf("%s: want %v, got %v", path, want, got)
		}
	}
}

func TestAnUnusableListMakesEveryPathSecret(t *testing.T) {
	for name, raw := range map[string]string{
		"not yaml":    "secret_files: [.env\n",
		"not a list":  "secret_files: .env\n",
		"bad pattern": "secret_files:\n  - \"[\"\n",
	} {
		r := Parse([]byte(raw))
		if r.Err() == nil || !r.Match("src/main.go") {
			t.Errorf("%s: want an error and every path secret", name)
		}
	}
	if r := Parse(nil); r.Err() != nil || !r.None() || r.Match(".env") {
		t.Error("an empty file protects nothing")
	}
}

// A file is secret when any list says so, so an exception of one list cannot undo another.
func TestCombinedListsProtectWhatAnyOfThemNames(t *testing.T) {
	disk := Parse([]byte("secret_files:\n  - .env\n  - \"!.env.example\"\n"))
	main := Parse([]byte("secret_files:\n  - .env.*\n  - certs/\n"))
	r := Combine(disk, main, Parse(nil))
	for path, want := range map[string]bool{".env": true, "certs/a.crt": true, ".env.example": true, "a.txt": false} {
		if got := r.Match(path); got != want {
			t.Errorf("%s: want %v, got %v", path, want, got)
		}
	}
	if !Combine(Parse(nil), nil).None() {
		t.Error("empty lists combine to nothing")
	}
	if Combine(disk, Parse([]byte("secret_files: ["))).Err() == nil {
		t.Error("a broken list makes the combination unusable")
	}
}
