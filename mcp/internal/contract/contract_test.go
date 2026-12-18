package contract_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/is-equal/nudge/mcp/internal/contract"
	"github.com/is-equal/nudge/mcp/internal/mcptest"
)

type echoIn struct {
	Items []string `json:"items" jsonschema:"items to echo"`
	Mode  string   `json:"mode,omitempty"`
}

func newServer(t *testing.T, cfg contract.Config, log *bytes.Buffer) *contract.Server {
	t.Helper()
	s, err := contract.NewServer(cfg, "test server", log)
	if err != nil {
		t.Fatal(err)
	}
	schema := contract.Schema[echoIn](contract.At("items", contract.Items(1, 3)), contract.At("mode", contract.Enum("a", "b")))
	contract.Add(s, contract.Tool{Name: "test_echo", Effect: contract.ReadOnly}, schema,
		func(ctx context.Context, c *contract.Call, in echoIn) contract.Result {
			if in.Mode == "b" {
				panic("boom")
			}
			return contract.Result{Summary: "echoed", Data: in.Items, Resources: in.Items}
		})
	contract.Add(s, contract.Tool{Name: "test_wipe", Effect: contract.Destructive}, contract.Schema[echoIn](),
		func(ctx context.Context, c *contract.Call, in echoIn) contract.Result {
			if err := s.RequireDestructive("wiping"); err != nil {
				return contract.Fail("Wipe refused", err)
			}
			return contract.OK("wiped", strings.Repeat("x", len(in.Items)*100000))
		})
	return s
}

func TestUnknownPropertyIsRejectedInsideTheEnvelope(t *testing.T) {
	c := mcptest.Connect(t, newServer(t, mcptest.Config("t", t.TempDir()), &bytes.Buffer{}))
	r := c.Call("test_echo", map[string]any{"items": []string{"a"}, "surprise": true})
	if r.Success || !r.IsError || !r.HasError(contract.InvalidArgument) || r.Operation != "test_echo" || !strings.Contains(r.Errors[0].Message, "surprise") {
		t.Fatalf("want INVALID_ARGUMENT envelope, got %+v", r)
	}
}

func TestSchemaLimitsAreEnforced(t *testing.T) {
	c := mcptest.Connect(t, newServer(t, mcptest.Config("t", t.TempDir()), &bytes.Buffer{}))
	for _, args := range []map[string]any{
		{"items": []string{}},
		{"items": []string{"a", "b", "c", "d"}},
		{"items": nil},
		{"items": []string{"a"}, "mode": "z"},
	} {
		if r := c.Call("test_echo", args); !r.HasError(contract.InvalidArgument) {
			t.Errorf("args %v: want INVALID_ARGUMENT, got %+v", args, r)
		}
	}
}

func TestSuccessHasEmptyListsAndNoOperationIDForReads(t *testing.T) {
	c := mcptest.Connect(t, newServer(t, mcptest.Config("t", t.TempDir()), &bytes.Buffer{}))
	r := c.Call("test_echo", map[string]any{"items": []string{"a"}})
	if !r.Success || r.Warnings == nil || r.Errors == nil || r.OperationID != "" || r.Summary != "echoed" {
		t.Fatalf("unexpected envelope %+v", r)
	}
}

func TestDestructiveToolNeedsTheServerFlag(t *testing.T) {
	c := mcptest.Connect(t, newServer(t, mcptest.Config("t", t.TempDir()), &bytes.Buffer{}))
	r := c.Call("test_wipe", map[string]any{"items": []string{"a"}})
	if r.Success || !r.HasError(contract.AuthorizationRequired) || !r.Errors[0].UserAction || !strings.HasPrefix(r.OperationID, "op_") {
		t.Fatalf("want AUTHORIZATION_REQUIRED with an operation id, got %+v", r)
	}
}

func TestReadProfileHidesWritingTools(t *testing.T) {
	cfg := mcptest.Config("t", t.TempDir())
	cfg.Profile = "read"
	c := mcptest.Connect(t, newServer(t, cfg, &bytes.Buffer{}))
	tools := c.Tools()
	if len(tools) != 1 || tools[0].Name != "test_echo" || !tools[0].Annotations.ReadOnlyHint {
		t.Fatalf("want only the read-only tool, got %d tools", len(tools))
	}
}

func TestOversizedResponseOfAReadToolFailsLoudly(t *testing.T) {
	cfg := mcptest.Config("t", t.TempDir())
	s := newServer(t, cfg, &bytes.Buffer{})
	contract.Add(s, contract.Tool{Name: "test_big", Effect: contract.ReadOnly}, contract.Schema[echoIn](),
		func(ctx context.Context, c *contract.Call, in echoIn) contract.Result {
			return contract.OK("big", strings.Repeat("x", 300000))
		})
	r := mcptest.Connect(t, s).Call("test_big", map[string]any{"items": []string{"a"}})
	if r.Success || !r.HasError(contract.ResponseTooLarge) || string(r.Data) != "null" {
		t.Fatalf("want RESPONSE_TOO_LARGE without data, got success=%v errors=%+v", r.Success, r.Errors)
	}
}

func TestPanicBecomesInternalErrorAndIsLogged(t *testing.T) {
	var log bytes.Buffer
	c := mcptest.Connect(t, newServer(t, mcptest.Config("t", t.TempDir()), &log))
	r := c.Call("test_echo", map[string]any{"items": []string{"a"}, "mode": "b"})
	if !r.HasError(contract.InternalError) || strings.Contains(r.Errors[0].Message, "boom") {
		t.Fatalf("want a generic INTERNAL_ERROR, got %+v", r.Errors)
	}
	if !strings.Contains(log.String(), "boom") || !strings.Contains(log.String(), `"tool":"test_echo"`) {
		t.Fatalf("the log misses the panic or the audit line: %s", log.String())
	}
}

func TestAuditLineNamesResourcesButNotArguments(t *testing.T) {
	var log bytes.Buffer
	c := mcptest.Connect(t, newServer(t, mcptest.Config("t", t.TempDir()), &log))
	c.Call("test_echo", map[string]any{"items": []string{"secret-looking-value"}, "mode": "a"})
	line := log.String()
	if !strings.Contains(line, `"msg":"tool_call"`) || !strings.Contains(line, `"duration_ms"`) || strings.Contains(line, `"mode"`) {
		t.Fatalf("unexpected audit line: %s", line)
	}
}

func TestRootsRejectSiblingPrefixDotDotAndOutsidePaths(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "allowed")
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	roots, err := contract.NewRoots([]string{root})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{filepath.Join(base, "allowed_evil", "x"), "../x", "sub/../../x", "/etc/passwd", "a\x00b"} {
		if _, _, e := roots.Resolve(p); e == nil {
			t.Errorf("%q: want an error", p)
		}
	}
	if _, rel, e := roots.Resolve("sub/./file"); e != nil || rel != filepath.Join("sub", "file") {
		t.Errorf("relative path inside: rel=%q err=%v", rel, e)
	}
}

func TestRootsRejectSymlinkThatLeavesTheRoot(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	outside := filepath.Join(base, "outside")
	for _, d := range []string{root, outside} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	roots, _ := contract.NewRoots([]string{root})
	if _, e := roots.ResolveExisting("link"); e == nil || e.Code != contract.PathNotAllowed {
		t.Fatalf("want PATH_NOT_ALLOWED, got %v", e)
	}
}

func TestRelativePathIsAmbiguousWithSeveralRoots(t *testing.T) {
	roots, _ := contract.NewRoots([]string{t.TempDir(), t.TempDir()})
	if _, _, e := roots.Resolve("file"); e == nil || e.Code != contract.AmbiguousTarget {
		t.Fatalf("want AMBIGUOUS_TARGET, got %v", e)
	}
}

func TestStateDirInsideARootIsRefused(t *testing.T) {
	root := t.TempDir()
	cfg := mcptest.Config("t", root)
	cfg.StateDir = filepath.Join(root, ".state", "backups")
	if _, err := contract.NewServer(cfg, "", &bytes.Buffer{}); err == nil {
		t.Fatal("want an error for a state dir inside the root")
	}
	cfg.StateDir = filepath.Dir(root)
	if _, err := contract.NewServer(cfg, "", &bytes.Buffer{}); err == nil {
		t.Fatal("want an error for a state dir that holds the root")
	}
	cfg.StateDir = t.TempDir()
	if _, err := contract.NewServer(cfg, "", &bytes.Buffer{}); err != nil {
		t.Fatalf("a state dir outside the root is valid: %v", err)
	}
}

func TestRootEscapeErrorIsRecognized(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(base, filepath.Join(root, "up")); err != nil {
		t.Fatal(err)
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	_, err = r.Open("up/root")
	if !contract.IsRootEscape(err) {
		t.Fatalf("os.Root escape error not recognized; Go may have changed its text: %v", err)
	}
	_, err = r.Open("../x")
	if !contract.IsRootEscape(err) {
		t.Fatalf("os.Root escape error for .. not recognized: %v", err)
	}
}
