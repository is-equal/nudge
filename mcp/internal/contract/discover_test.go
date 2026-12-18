package contract_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/is-equal/nudge/mcp/internal/contract"
	"github.com/is-equal/nudge/mcp/internal/mcptest"
)

func realDir(t *testing.T, dir string) string {
	t.Helper()
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	return real
}

func codexMeta(dir string) map[string]any {
	return map[string]any{"codex/sandbox-state": map[string]any{"sandboxCwd": mcptest.FileURI(dir)}}
}

func echo(items ...string) map[string]any { return map[string]any{"items": items} }

func TestAServerWithoutRootTakesTheFoldersTheClientOffersOnEveryProtocol(t *testing.T) {
	// 2025-11-25 is what Antigravity 1.6 negotiates; the newest protocol answers through a retry.
	for _, protocol := range []string{"", "2025-11-25", "2025-06-18"} {
		dir := t.TempDir()
		log := &bytes.Buffer{}
		s := newServer(t, mcptest.Config("t"), log)
		c := mcptest.ConnectWith(t, s, mcptest.ClientOptions{Roots: []string{dir}, Protocol: protocol})
		if r := c.Call("test_echo", echo("a")); !r.Success {
			t.Fatalf("%q: want success, got %+v", protocol, r)
		}
		if got := s.Roots.Dirs(); len(got) != 1 || got[0] != realDir(t, dir) {
			t.Fatalf("%q: want root %s, got %v", protocol, dir, got)
		}
		if !strings.Contains(log.String(), `"source":"roots/list"`) {
			t.Fatalf("%q: want the source of the roots in the log, got %s", protocol, log)
		}
	}
}

func TestAClientThatOffersNoRootAnswersWithAnErrorThatNamesTheFlag(t *testing.T) {
	s := newServer(t, mcptest.Config("t"), &bytes.Buffer{})
	c := mcptest.ConnectWith(t, s, mcptest.ClientOptions{})
	r := c.Call("test_echo", echo("a"))
	if r.Success || !r.HasError(contract.InvalidState) || !strings.Contains(r.Errors[0].Message, "--root") {
		t.Fatalf("want INVALID_STATE, got %+v", r)
	}
}

func TestAServerWithoutRootTakesTheCodexSessionFolderAndRefusesAnotherProject(t *testing.T) {
	dir, other := t.TempDir(), t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	s := newServer(t, mcptest.Config("t"), &bytes.Buffer{})
	c := mcptest.ConnectWith(t, s, mcptest.ClientOptions{Name: "codex-mcp-client", NoRoots: true})
	if _, ok := c.InitializeResult().Capabilities.Experimental["codex/sandbox-state"]; !ok {
		t.Fatalf("want the Codex capability advertised, got %+v", c.InitializeResult().Capabilities)
	}
	if r := c.CallMeta("test_echo", echo("a"), codexMeta(dir)); !r.Success {
		t.Fatalf("want success, got %+v", r)
	}
	if got := s.Roots.Dirs(); len(got) != 1 || got[0] != realDir(t, dir) {
		t.Fatalf("want root %s, got %v", dir, got)
	}
	if r := c.CallMeta("test_echo", echo("a"), codexMeta(filepath.Join(dir, "sub"))); !r.Success {
		t.Fatalf("a session inside the project is the same project, got %+v", r)
	}
	r := c.CallMeta("test_echo", echo("a"), codexMeta(other))
	if r.Success || !r.HasError(contract.InvalidState) {
		t.Fatalf("want INVALID_STATE for a session in another project, got %+v", r)
	}
	if got := s.Roots.Dirs(); got[0] != realDir(t, dir) {
		t.Fatalf("the roots must not change, got %v", got)
	}
}

func TestAServerWithoutAnyFolderAsksThePersonForARootAndTriesAgainOnTheNextCall(t *testing.T) {
	dir := t.TempDir()
	s := newServer(t, mcptest.Config("t"), &bytes.Buffer{})
	c := mcptest.ConnectWith(t, s, mcptest.ClientOptions{NoRoots: true})
	r := c.Call("test_echo", echo("a"))
	if r.Success || !r.HasError(contract.InvalidState) || !r.Errors[0].UserAction || !strings.Contains(r.Errors[0].Message, "--root") {
		t.Fatalf("want INVALID_STATE that names --root, got %+v", r)
	}
	if s.Roots != nil {
		t.Fatalf("want no roots, got %v", s.Roots.Dirs())
	}
	if r := c.CallMeta("test_echo", echo("a"), codexMeta(dir)); !r.Success {
		t.Fatalf("want the next call to bind, got %+v", r)
	}
}

func TestAClientWithAnEmptyRootListFallsBackToTheCodexFolder(t *testing.T) {
	dir := t.TempDir()
	s := newServer(t, mcptest.Config("t"), &bytes.Buffer{})
	c := mcptest.ConnectWith(t, s, mcptest.ClientOptions{})
	if r := c.CallMeta("test_echo", echo("a"), codexMeta(dir)); !r.Success {
		t.Fatalf("want success, got %+v", r)
	}
}

func TestTheHomeFolderAFolderAboveItAndTheFilesystemRootAreRefusedAsTheProjectFolder(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home folder")
	}
	for _, dir := range []string{home, filepath.Dir(home), string(filepath.Separator)} {
		s := newServer(t, mcptest.Config("t"), &bytes.Buffer{})
		c := mcptest.ConnectWith(t, s, mcptest.ClientOptions{NoRoots: true})
		r := c.CallMeta("test_echo", echo("a"), codexMeta(dir))
		if r.Success || !r.HasError(contract.InvalidState) || !strings.Contains(r.Errors[0].Message, "too broad") {
			t.Fatalf("%s: want INVALID_STATE too broad, got %+v", dir, r)
		}
	}
}

func TestAServerWithRootIgnoresTheClientFolders(t *testing.T) {
	dir, other := t.TempDir(), t.TempDir()
	s := newServer(t, mcptest.Config("t", dir), &bytes.Buffer{})
	c := mcptest.ConnectWith(t, s, mcptest.ClientOptions{Roots: []string{other}})
	if _, ok := c.InitializeResult().Capabilities.Experimental["codex/sandbox-state"]; ok {
		t.Fatal("a server with --root must not ask Codex for its folder")
	}
	if r := c.CallMeta("test_echo", echo("a"), codexMeta(other)); !r.Success {
		t.Fatalf("want success, got %+v", r)
	}
	if got := s.Roots.Dirs(); got[0] != realDir(t, dir) {
		t.Fatalf("want root %s, got %v", dir, got)
	}
}

func TestTheResponseLimitFollowsTheClientUnlessThePersonSetIt(t *testing.T) {
	for _, tc := range []struct {
		client string
		set    bool
		want   int
	}{
		{"codex-mcp-client", false, 24 * 1024},
		{"antigravity-client", false, 8 * 1024},
		{"claude-code", false, 48 * 1024},
		{"antigravity-client", true, 48 * 1024},
	} {
		cfg := mcptest.Config("t", t.TempDir())
		cfg.LimitSet = tc.set
		s := newServer(t, cfg, &bytes.Buffer{})
		c := mcptest.ConnectWith(t, s, mcptest.ClientOptions{Name: tc.client})
		c.Call("test_echo", echo("a"))
		if got := s.MaxResponseBytes(); got != tc.want {
			t.Fatalf("%s (set %v): want %d, got %d", tc.client, tc.set, tc.want, got)
		}
	}
}

func TestTheLimitFlagIsRecordedAsSetByThePerson(t *testing.T) {
	cfg, err := contract.ParseFlags("t", "test", []string{"--max-response-bytes", "65536"}, nil)
	if err != nil || !cfg.LimitSet || cfg.MaxResponseBytes != 65536 {
		t.Fatalf("want the flag recorded, got %+v %v", cfg, err)
	}
	cfg, err = contract.ParseFlags("t", "test", nil, nil)
	if err != nil || cfg.LimitSet || cfg.Roots != nil {
		t.Fatalf("want the default and no root, got %+v %v", cfg, err)
	}
}
