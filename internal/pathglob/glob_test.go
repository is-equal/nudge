package pathglob

import "testing"

func TestEachBraceAlternativeMatchesByNameOrFromTheRootOnItsOwn(t *testing.T) {
	cases := []struct {
		glob, path string
		want       bool
	}{
		{"{docs/language.md,AGENTS.md}", "docs/language.md", true},
		{"{docs/language.md,AGENTS.md}", "AGENTS.md", true},
		{"{docs/language.md,AGENTS.md}", "bench/work/AGENTS.md", true},
		{"{docs/language.md,./AGENTS.md}", "AGENTS.md", true},
		{"{docs/language.md,./AGENTS.md}", "bench/work/AGENTS.md", false},
		{"{docs/language.md,./AGENTS.md}", "bench/docs/language.md", false},
	}
	for _, c := range cases {
		g, err := Compile(c.glob)
		if err != nil {
			t.Fatalf("%s: %v", c.glob, err)
		}
		if got := g.Match(c.path); got != c.want {
			t.Errorf("%s on %s: got %v, want %v", c.glob, c.path, got, c.want)
		}
	}
}
