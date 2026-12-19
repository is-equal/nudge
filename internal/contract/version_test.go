package contract_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/is-equal/nudge/internal/contract"
	"github.com/is-equal/nudge/internal/mcptest"
)

func TestAServerOlderThanItsPluginWarnsOnceOnItsFirstResponse(t *testing.T) {
	cfg := mcptest.Config("git-mcp", t.TempDir())
	cfg.Version, cfg.ExpectVersion = "0.1.0", "0.2.0"
	c := mcptest.Connect(t, newServer(t, cfg, &bytes.Buffer{}))
	first := c.Call("test_echo", echo("a"))
	if len(first.Warnings) != 1 || !strings.Contains(first.Warnings[0], "0.1.0") || !strings.Contains(first.Warnings[0], "0.2.0") || !strings.Contains(first.Warnings[0], "install script") {
		t.Fatalf("want one version warning, got %v", first.Warnings)
	}
	if second := c.Call("test_echo", echo("a")); len(second.Warnings) != 0 {
		t.Fatalf("want the warning only once, got %v", second.Warnings)
	}
}

func TestAServerAtOrAboveItsPluginVersionOrALocalBuildDoesNotWarn(t *testing.T) {
	for _, tc := range []struct{ have, want string }{
		{"0.2.0", "0.2.0"}, {"0.3.0", "0.2.0"}, {"1.0.0", "0.9.9"}, {"dev", "0.2.0"}, {"0.1.0", ""},
	} {
		cfg := mcptest.Config("git-mcp", t.TempDir())
		cfg.Version, cfg.ExpectVersion = tc.have, tc.want
		c := mcptest.Connect(t, newServer(t, cfg, &bytes.Buffer{}))
		if r := c.Call("test_echo", echo("a")); len(r.Warnings) != 0 {
			t.Fatalf("%s for %q: want no warning, got %v", tc.have, tc.want, r.Warnings)
		}
	}
}

func TestOlderComparesEachPartAsANumber(t *testing.T) {
	cfg := mcptest.Config("git-mcp", t.TempDir())
	cfg.Version, cfg.ExpectVersion = "0.9.0", "0.10.0"
	c := mcptest.Connect(t, newServer(t, cfg, &bytes.Buffer{}))
	if r := c.Call("test_echo", echo("a")); len(r.Warnings) != 1 {
		t.Fatalf("0.9.0 is older than 0.10.0, got %v", r.Warnings)
	}
}

func TestOnlyATaggedModuleVersionCounts(t *testing.T) {
	for in, want := range map[string]string{
		"v0.1.0":                             "0.1.0",
		"v1.2.3-rc.1":                        "1.2.3-rc.1",
		"(devel)":                            "dev",
		"":                                   "dev",
		"v0.0.0-20261218211857-0e31505a64e1": "dev",
		"v0.0.0-20261218211857-0e31505a64e1+dirty": "dev",
		"v0.1.1-0.20261218211857-0e31505a64e1":     "dev",
		"v0.1.0+dirty":                             "dev",
	} {
		if got := contract.ModuleVersionOf(in); got != want {
			t.Errorf("%q: want %q, got %q", in, want, got)
		}
	}
}

func TestOnlyAModuleWithItsChecksumCountsAsAGoInstall(t *testing.T) {
	for _, tc := range []struct{ ver, sum, want, origin string }{
		{"v0.1.0", "h1:abc=", "0.1.0", contract.OriginGoInstall},
		{"v0.1.0", "", "dev", contract.OriginDev},
		{"(devel)", "", "dev", contract.OriginDev},
		{"v0.0.0-20261218211857-0e31505a64e1+dirty", "", "dev", contract.OriginDev},
	} {
		v, origin := contract.DescribeOf(tc.ver, tc.sum)
		if v != tc.want || origin != tc.origin {
			t.Errorf("%q %q: want %q %q, got %q %q", tc.ver, tc.sum, tc.want, tc.origin, v, origin)
		}
	}
}

func TestTheVersionLineNamesTheOrigin(t *testing.T) {
	if got := contract.VersionLine("git-mcp", "0.2.0"); got != "git-mcp 0.2.0 (release)" {
		t.Fatalf("got %q", got)
	}
}

func TestTheUpdateCommandFollowsTheWayTheBinaryWasInstalled(t *testing.T) {
	if got := contract.UpdateCommand("git-mcp", contract.OriginGoInstall, "0.2.0"); got != "go install github.com/is-equal/nudge/cmd/git-mcp@v0.2.0" {
		t.Fatalf("go install: %q", got)
	}
	if got := contract.UpdateCommand("git-mcp", contract.OriginRelease, "0.2.0"); !strings.Contains(got, "install script") || !strings.Contains(got, "0.2.0") {
		t.Fatalf("release: %q", got)
	}
}

func TestOnlyAMajorOrMinorReleaseMakesABinaryTooOld(t *testing.T) {
	for _, tc := range []struct {
		have, want string
		older      bool
	}{
		{"0.1.0", "0.1.5", false},
		{"0.1.9", "0.2.0", true},
		{"1.4.0", "2.0.0", true},
		{"0.2.0", "0.1.9", false},
		{"dev", "0.2.0", false},
	} {
		if got := contract.OlderMinor(tc.have, tc.want); got != tc.older {
			t.Errorf("%s < %s: got %v", tc.have, tc.want, got)
		}
	}
}

func TestWithNoVersionTheUpdateCommandTakesTheLatestRelease(t *testing.T) {
	if got := contract.UpdateCommand("git-mcp", contract.OriginGoInstall, ""); got != "go install github.com/is-equal/nudge/cmd/git-mcp@latest" {
		t.Fatalf("go install: %q", got)
	}
	if got := contract.UpdateCommand("git-mcp", contract.OriginRelease, ""); strings.Contains(got, "with the version") {
		t.Fatalf("release: %q", got)
	}
}
