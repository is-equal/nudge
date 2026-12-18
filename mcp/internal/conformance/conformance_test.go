// Package conformance checks every tool of both servers against the shared contract, so a new
// tool cannot ship without the envelope, the annotations and the profile rules.
package conformance_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/is-equal/nudge/mcp/internal/contract"
	"github.com/is-equal/nudge/mcp/internal/fsops"
	"github.com/is-equal/nudge/mcp/internal/gitops"
	"github.com/is-equal/nudge/mcp/internal/mcptest"
)

type built struct {
	name   string
	server *contract.Server
	client *mcptest.Client
}

// build starts one server in memory with the given profile.
func build(t *testing.T, which, profile string) built {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root, state := filepath.Join(base, "root"), filepath.Join(base, "state")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	name := map[string]string{"fs": "filesystem-mcp", "git": "git-mcp"}[which]
	cfg := mcptest.Config(name, root)
	cfg.StateDir, cfg.Profile = state, profile
	s, err := contract.NewServer(cfg, "test", mcptest.Discard)
	if err != nil {
		t.Fatal(err)
	}
	switch which {
	case "fs":
		err = fsops.Register(s, fsops.Options{})
	default:
		err = gitops.Register(s, gitops.Options{})
	}
	if err != nil {
		t.Fatal(err)
	}
	return built{name: which, server: s, client: mcptest.Connect(t, s)}
}

func servers(t *testing.T, profile string) []built {
	return []built{build(t, "fs", profile), build(t, "git", profile)}
}

func TestEveryToolRejectsAnUnknownPropertyInAFullEnvelope(t *testing.T) {
	for _, b := range servers(t, "write") {
		for _, tool := range b.server.Tools() {
			r := b.client.Call(tool.Name, map[string]any{"surprise_property": true})
			switch {
			case r.Success || !r.IsError || !r.HasError(contract.InvalidArgument):
				t.Errorf("%s: want INVALID_ARGUMENT, got success=%v errors=%+v", tool.Name, r.Success, r.Errors)
			case r.Operation != tool.Name || r.Summary == "":
				t.Errorf("%s: the envelope needs operation and summary: %+v", tool.Name, r)
			case r.Warnings == nil || r.Errors == nil:
				t.Errorf("%s: warnings and errors must be arrays, not null", tool.Name)
			case string(r.Data) != "null":
				t.Errorf("%s: a failed validation has no data: %s", tool.Name, r.Data)
			case r.Errors[0].Code == "" || r.Errors[0].Message == "":
				t.Errorf("%s: the error needs a code and a message: %+v", tool.Name, r.Errors[0])
			}
		}
	}
}

func TestEveryToolThatChangesSomethingReturnsAnOperationIDAndAReadToolDoesNot(t *testing.T) {
	for _, b := range servers(t, "write") {
		for _, tool := range b.server.Tools() {
			r := b.client.Call(tool.Name, map[string]any{"surprise_property": true})
			hasID := strings.HasPrefix(r.OperationID, "op_")
			if wantID := tool.Effect != contract.ReadOnly; hasID != wantID {
				t.Errorf("%s: effect %d, operation_id %q", tool.Name, tool.Effect, r.OperationID)
			}
		}
	}
}

func TestEveryToolAnnotationMatchesItsEffect(t *testing.T) {
	for _, b := range servers(t, "write") {
		effects := map[string]contract.Tool{}
		for _, tool := range b.server.Tools() {
			effects[tool.Name] = tool
		}
		listed := b.client.Tools()
		if len(listed) != len(effects) {
			t.Errorf("%s: the client sees %d tools, the server registered %d", b.name, len(listed), len(effects))
		}
		for _, l := range listed {
			tool, ok := effects[l.Name]
			a := l.Annotations
			switch {
			case !ok || a == nil:
				t.Errorf("%s: no effect or no annotations", l.Name)
			case a.ReadOnlyHint != (tool.Effect == contract.ReadOnly):
				t.Errorf("%s: readOnlyHint %v for effect %d", l.Name, a.ReadOnlyHint, tool.Effect)
			case a.DestructiveHint == nil || *a.DestructiveHint != (tool.Effect == contract.Destructive):
				t.Errorf("%s: destructiveHint %v for effect %d", l.Name, a.DestructiveHint, tool.Effect)
			case a.IdempotentHint != tool.Idempotent:
				t.Errorf("%s: idempotentHint %v, want %v", l.Name, a.IdempotentHint, tool.Idempotent)
			case a.OpenWorldHint == nil || *a.OpenWorldHint != tool.Network:
				t.Errorf("%s: openWorldHint %v, want %v", l.Name, a.OpenWorldHint, tool.Network)
			case l.Description == "" || l.InputSchema == nil:
				t.Errorf("%s: a tool needs a description and an input schema", l.Name)
			}
		}
	}
}

func TestReadProfileOffersEveryReadToolAndNothingElse(t *testing.T) {
	for _, which := range []string{"fs", "git"} {
		write, read := build(t, which, "write"), build(t, which, "read")
		wantRead := map[string]bool{}
		for _, tool := range write.server.Tools() {
			if tool.Effect == contract.ReadOnly {
				wantRead[tool.Name] = true
			}
		}
		got := read.client.Tools()
		if len(got) != len(wantRead) || len(wantRead) == 0 {
			t.Errorf("%s: the read profile lists %d tools, want the %d read tools", which, len(got), len(wantRead))
		}
		for _, l := range got {
			if !wantRead[l.Name] || !l.Annotations.ReadOnlyHint {
				t.Errorf("%s: the read profile lists %s, which is not a read tool", which, l.Name)
			}
		}
	}
}

// docTools reads the tool names of a doc page, in the order of its tables.
func docTools(t *testing.T, file, prefix string) (names map[string]bool, text string) {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("..", "..", "docs", file))
	if err != nil {
		t.Fatal(err)
	}
	names = map[string]bool{}
	for _, m := range regexp.MustCompile("`("+prefix+"[a-z_]+)`").FindAllStringSubmatch(string(body), -1) {
		names[m[1]] = true
	}
	return names, string(body)
}

func TestTheDocsListExactlyTheRegisteredTools(t *testing.T) {
	cases := map[string]struct {
		file, prefix string
		count        int
	}{"git": {"git-mcp.md", "git_", 43}, "fs": {"filesystem-mcp.md", "filesystem_", 10}}
	for which, c := range cases {
		b := build(t, which, "write")
		registered := map[string]bool{}
		for _, tool := range b.server.Tools() {
			registered[tool.Name] = true
		}
		if len(registered) != c.count {
			t.Errorf("%s: the server has %d tools, the docs say %d", which, len(registered), c.count)
		}
		documented, text := docTools(t, c.file, c.prefix)
		for name := range registered {
			if !documented[name] {
				t.Errorf("%s: %s is registered and not in the docs", which, name)
			}
		}
		for name := range documented {
			if !registered[name] {
				t.Errorf("%s: %s is in the docs and not registered", which, name)
			}
		}
		if which == "git" && !strings.Contains(text, "The server has 43 tools: 17 read tools and 26 write tools") {
			t.Errorf("the git docs must state 43 tools, 17 read and 26 write")
		}
	}
}

func TestGitDocsMarkExactlyTheDestructiveToolsWithAStar(t *testing.T) {
	b := build(t, "git", "write")
	body, err := os.ReadFile(filepath.Join("..", "..", "docs", "git-mcp.md"))
	if err != nil {
		t.Fatal(err)
	}
	starred := map[string]bool{}
	for _, m := range regexp.MustCompile("`(git_[a-z_]+)`\\*").FindAllStringSubmatch(string(body), -1) {
		starred[m[1]] = true
	}
	for _, tool := range b.server.Tools() {
		if starred[tool.Name] != (tool.Effect == contract.Destructive) {
			t.Errorf("%s: starred in the docs %v, effect %d", tool.Name, starred[tool.Name], tool.Effect)
		}
	}
	read := 0
	for _, tool := range b.server.Tools() {
		if tool.Effect == contract.ReadOnly {
			read++
		}
	}
	if read != 17 {
		t.Errorf("the docs say 17 read tools, the server has %d", read)
	}
}
