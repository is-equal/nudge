package gitops_test

import (
	"bytes"
	"path/filepath"
	"testing"

	"github.com/is-equal/nudge/mcp/internal/contract"
	"github.com/is-equal/nudge/mcp/internal/gitops"
	"github.com/is-equal/nudge/mcp/internal/mcptest"
)

// A plugin starts git-mcp without --root. Codex then sends the folder of its session with every
// call, and the server serves that repository.
func TestAServerWithoutRootServesTheRepositoryOfTheCodexSession(t *testing.T) {
	dir := seededRepo(t)
	cfg := mcptest.Config("git-mcp")
	cfg.StateDir = filepath.Join(isolatedHome, "state")
	s, err := contract.NewServer(cfg, "test", &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	if err := gitops.Register(s, gitops.Options{}); err != nil {
		t.Fatal(err)
	}
	c := mcptest.ConnectWith(t, s, mcptest.ClientOptions{Name: "codex-mcp-client", NoRoots: true})
	meta := map[string]any{"codex/sandbox-state": map[string]any{"sandboxCwd": mcptest.FileURI(dir)}}
	write(t, dir, "new.txt", "new\n")
	r := c.CallMeta("git_create_commit", args{"message": "feat: add new", "paths": []string{"new.txt"}}, meta)
	if !r.Success {
		t.Fatalf("commit: %+v", r)
	}
	if got := git(t, dir, "log", "-1", "--format=%s"); got != "feat: add new" {
		t.Fatalf("want the commit in the session repository, got %q", got)
	}
}
