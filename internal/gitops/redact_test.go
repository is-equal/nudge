package gitops

import "testing"

func TestRedactHidesEverythingBeforeTheLastAtOfTheAuthority(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"https://user:p@ss@github.com/r.git":   "https://***@github.com/r.git",
		"https://user:pa:ss@host:8443/x":       "https://***@host:8443/x",
		"ssh://user@host/x":                    "ssh://***@host/x",
		"fatal: 'https://u:t@h/r': failed":     "fatal: 'https://***@h/r': failed",
		"https://github.com/r.git and a@b.com": "https://github.com/r.git and a@b.com",
		"scp style git@github.com:o/r.git":     "scp style git@github.com:o/r.git",
	}
	for in, want := range cases {
		if got := redact(in); got != want {
			t.Errorf("redact(%q) = %q, want %q", in, got, want)
		}
	}
}
