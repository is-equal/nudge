package fsops_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/is-equal/nudge/mcp/internal/contract"
	"github.com/is-equal/nudge/mcp/internal/fsops"
	"github.com/is-equal/nudge/mcp/internal/mcptest"
)

func TestMovingADirectoryOntoItsOwnAncestorOrDescendantIsRefusedAndDeletesNothing(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("dir/sub/a.txt", "A")
	e.put("dir/b.txt", "B")
	before := snapshot(t, e.root)
	for _, c := range []map[string]any{
		ch("op", "move", "path", "dir/sub", "to", "dir", "overwrite", true),
		ch("op", "copy", "path", "dir/sub", "to", "dir", "overwrite", true, "recursive", true),
		ch("op", "move", "path", "dir", "to", "dir/sub", "overwrite", true),
		ch("op", "move", "path", "dir", "to", "dir", "overwrite", true),
	} {
		r, _ := e.apply(changes(c))
		if r.Success || !r.HasError(contract.InvalidArgument) {
			t.Fatalf("%v: want INVALID_ARGUMENT, got %+v", c, r.Errors)
		}
	}
	if snapshot(t, e.root) != before {
		t.Fatal("a refused move changed the disk")
	}
}

func TestRenamingADirectoryByCaseOnlyKeepsItsContent(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("Docs/a.txt", "A")
	r, _ := e.apply(changes(ch("op", "move", "path", "Docs", "to", "docs", "overwrite", true)))
	if !r.Success || e.get("docs/a.txt") != "A" {
		t.Fatalf("case-only rename must keep the content: %+v", r.Errors)
	}
}

func TestReplacingANonEmptyDirectoryNeedsTheDestructiveFlag(t *testing.T) {
	t.Parallel()
	for _, op := range []string{"move", "copy"} {
		e := newEnv(t)
		e.put("a/x.txt", "X")
		e.put("b/y.txt", "Y")
		c := ch("op", op, "path", "a", "to", "b", "overwrite", true, "recursive", op == "copy")
		if op == "move" {
			delete(c, "recursive")
		}
		p := e.c.Call("filesystem_preview_changes", changes(c))
		if !strings.Contains(string(p.Data), string(contract.AuthorizationRequired)) {
			t.Fatalf("%s: the preview must show the conflict: %s", op, p.Data)
		}
		r, _ := e.apply(changes(c))
		if r.Success || !r.HasError(contract.AuthorizationRequired) || e.get("b/y.txt") != "Y" {
			t.Fatalf("%s: want AUTHORIZATION_REQUIRED and no change: %+v", op, r.Errors)
		}
	}
	e := newEnv(t, withConfig(allowDestructive))
	e.put("a/x.txt", "X")
	e.put("b/y.txt", "Y")
	if r, _ := e.apply(changes(ch("op", "move", "path", "a", "to", "b", "overwrite", true))); !r.Success || e.exists("b/y.txt") || e.get("b/x.txt") != "X" {
		t.Fatalf("with the flag the move replaces the directory: %+v", r.Errors)
	}
}

func TestMovingBetweenRootsKeepsSymlinksAndNeverRemovesWhatWasNotCopied(t *testing.T) {
	t.Parallel()
	base, _ := filepath.EvalSymlinks(t.TempDir())
	a, b, state := filepath.Join(base, "a"), filepath.Join(base, "b"), filepath.Join(base, "state")
	os.Mkdir(a, 0o755)
	os.Mkdir(b, 0o755)
	os.MkdirAll(filepath.Join(a, "dir"), 0o755)
	os.WriteFile(filepath.Join(a, "dir", "f.txt"), []byte("F"), 0o644)
	os.Symlink("../elsewhere", filepath.Join(a, "dir", "link"))
	cfg := mcptest.Config("filesystem-mcp", a, b)
	cfg.StateDir = state
	s, err := contract.NewServer(cfg, "t", mcptest.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if err := fsops.Register(s, fsops.Options{}); err != nil {
		t.Fatal(err)
	}
	c := mcptest.Connect(t, s)
	r := c.Call("filesystem_apply_changes", changes(ch("op", "move", "path", filepath.Join(a, "dir"), "to", filepath.Join(b, "dir"))))
	if !r.Success {
		t.Fatalf("%+v", r.Errors)
	}
	if target, err := os.Readlink(filepath.Join(b, "dir", "link")); err != nil || target != "../elsewhere" {
		t.Fatalf("the symlink must be recreated: %q %v", target, err)
	}
	if _, err := os.Lstat(filepath.Join(a, "dir")); err == nil {
		t.Fatal("the source must be gone after a complete move")
	}
}

func TestMovingADirectoryOntoItsAncestorWrittenWithAnotherCaseIsRefused(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withConfig(allowDestructive))
	e.put("Up/sub/a.txt", "A")
	e.put("Up/b.txt", "B")
	if _, err := os.Stat(filepath.Join(e.root, "up")); err != nil {
		t.Skip("the disk is case-sensitive")
	}
	r, _ := e.apply(changes(ch("op", "move", "path", "up/sub", "to", "Up", "overwrite", true)))
	if r.Success || !r.HasError(contract.InvalidArgument) || e.get("Up/sub/a.txt") != "A" || e.get("Up/b.txt") != "B" {
		t.Fatalf("want INVALID_ARGUMENT and no change: %+v", r.Errors)
	}
}

func TestCopyKeepsTheLinkTextAndWarnsWhenItNowLeavesTheRoot(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a/b/f.txt", "F")
	e.put("x", "X")
	e.link("a/b/link", "../../x")
	args := changes(ch("op", "copy", "path", "a/b", "to", "b2", "recursive", true))
	p := e.c.Call("filesystem_preview_changes", args)
	if !strings.Contains(string(p.Data), "outside the root") {
		t.Fatalf("the preview must name the risk: %s", p.Data)
	}
	r, _ := e.apply(args)
	target, err := os.Readlink(filepath.Join(e.root, "b2", "link"))
	if !r.Success || err != nil || target != "../../x" {
		t.Fatalf("the link text must be kept: %q %v %+v", target, err, r.Errors)
	}
	if len(r.Warnings) == 0 || !strings.Contains(strings.Join(r.Warnings, " "), "b2/link") {
		t.Fatalf("want a warning that names the link: %v", r.Warnings)
	}
}
