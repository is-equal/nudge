package fsops_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/is-equal/nudge/mcp/internal/contract"
	"github.com/is-equal/nudge/mcp/internal/fsops"
	"github.com/is-equal/nudge/mcp/internal/mcptest"
)

func TestMovingADirectoryOntoItsOwnAncestorOrDescendantIsRefusedAndDeletesNothing(t *testing.T) {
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
	e := newEnv(t)
	e.put("Docs/a.txt", "A")
	r, _ := e.apply(changes(ch("op", "move", "path", "Docs", "to", "docs", "overwrite", true)))
	if !r.Success || e.get("docs/a.txt") != "A" {
		t.Fatalf("case-only rename must keep the content: %+v", r.Errors)
	}
}

func TestReplacingANonEmptyDirectoryNeedsTheDestructiveFlag(t *testing.T) {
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

func TestRollbackAfterMovingADirectoryWithARelativeSymlinkLosesNothing(t *testing.T) {
	e := newEnv(t)
	e.put("dir/a.txt", "A")
	e.put("shared/s.txt", "S")
	e.link("dir/up", "../shared")
	before := snapshot(t, e.root)
	r, d := e.apply(changes(
		ch("op", "move", "path", "dir", "to", "dir2"),
		ch("op", "edit", "path", "missing.txt", "edits", edits("a", "b")),
	))
	if r.Success || !d.RolledBack {
		t.Fatalf("want a rollback: %+v %+v", r.Errors, d)
	}
	if snapshot(t, e.root) != before {
		t.Fatalf("the rollback lost data:\n%s\n---\n%s", before, snapshot(t, e.root))
	}
}

func TestRestoreWritesOnlyPermissionBitsFromAManifest(t *testing.T) {
	e := newEnv(t)
	e.put("a.txt", "A1")
	id := decode[struct {
		ID string `json:"backup_id"`
	}](t, e.c.Call("filesystem_create_backup", map[string]any{"paths": []any{"a.txt"}})).ID
	manifest := filepath.Join(e.backupDir(), id, "manifest.json")
	body, _ := os.ReadFile(manifest)
	mode := fmt.Sprint(uint32(os.ModeSetuid | 0o755))
	tampered := strings.Replace(string(body), `"mode": 420`, `"mode": `+mode, 1)
	if tampered == string(body) {
		t.Fatalf("manifest has no mode to tamper: %s", body)
	}
	os.WriteFile(manifest, []byte(tampered), 0o600)
	e.put("a.txt", "A2")
	if r := e.c.Call("filesystem_restore_backup", map[string]any{"backup_id": id}); !r.Success {
		t.Fatalf("%+v", r.Errors)
	}
	if st, _ := os.Stat(filepath.Join(e.root, "a.txt")); st.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
		t.Fatalf("restore set special mode bits: %v", st.Mode())
	}
}

func TestRangedReadOfAHugeFileIsRefusedInsteadOfHashingIt(t *testing.T) {
	e := newEnv(t, withOptions(fsops.Options{MaxFileBytes: 10}))
	e.put("big.txt", strings.Repeat("x\n", 500))
	d, ok := read(e, ch("path", "big.txt", "start_line", 1, "end_line", 2))
	if ok || d.Files[0].Error == nil || d.Files[0].Error.Code != contract.LimitExceeded {
		t.Fatalf("want LIMIT_EXCEEDED: %+v", d.Files[0])
	}
}

func TestSkippedItemsOfAnExhaustedBudgetFailWithLimitExceeded(t *testing.T) {
	e := newEnv(t, withConfig(func(c *contract.Config) { c.MaxResponseBytes = 8192 }))
	var items []any
	for _, n := range []string{"a", "b", "c", "d", "e", "f"} {
		e.put(n+".txt", strings.Repeat("x", 3000))
		items = append(items, ch("path", n+".txt"))
	}
	r := e.c.Call("filesystem_read_files", map[string]any{"items": items, "max_bytes_per_file": 3000})
	d := decode[readData](t, r)
	last := d.Files[len(d.Files)-1]
	if r.Success || last.Error == nil || last.Error.Code != contract.LimitExceeded || !last.Truncated {
		t.Fatalf("a skipped item needs an item error: success=%v %+v", r.Success, last)
	}
}

func TestStateTokenCoversTheContentOfADirectoryTheChangeActsOn(t *testing.T) {
	e := newEnv(t)
	e.put("dir/a.txt", "A")
	args := changes(ch("op", "move", "path", "dir", "to", "dir2"))
	p := e.c.Call("filesystem_preview_changes", args)
	args["state_token"] = decode[struct {
		T string `json:"state_token"`
	}](t, p).T
	e.put("dir/a.txt", "changed inside the directory")
	r, _ := e.apply(args)
	if r.Success || !r.HasError(contract.ConcurrentModification) || !e.exists("dir") {
		t.Fatalf("want CONCURRENT_MODIFICATION: %+v", r.Errors)
	}
}

func TestStateTokenOfAHugeDirectoryIsRefusedInsteadOfGuessed(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < 1010; i++ {
		e.put(fmt.Sprintf("dir/f%04d.txt", i), "x")
	}
	args := changes(ch("op", "move", "path", "dir", "to", "dir2"))
	p := e.c.Call("filesystem_preview_changes", args)
	args["state_token"] = decode[struct {
		T string `json:"state_token"`
	}](t, p).T
	r, _ := e.apply(args)
	if r.Success || !r.HasError(contract.LimitExceeded) || !strings.Contains(r.Errors[0].Message, "state_token") || !e.exists("dir") {
		t.Fatalf("want LIMIT_EXCEEDED about state_token: %+v", r.Errors)
	}
}

func TestMovingBetweenRootsKeepsSymlinksAndNeverRemovesWhatWasNotCopied(t *testing.T) {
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

func TestUnreadableEntriesAreReportedAsWarnings(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read everything")
	}
	e := newEnv(t)
	e.put("ok.txt", "x")
	e.put("locked/f.txt", "x")
	locked := filepath.Join(e.root, "locked")
	os.Chmod(locked, 0)
	t.Cleanup(func() { os.Chmod(locked, 0o755) })
	l := e.c.Call("filesystem_list_directory", map[string]any{"depth": 2})
	s := e.c.Call("filesystem_search", map[string]any{"mode": "text", "query": "x"})
	if len(l.Warnings) == 0 || len(s.Warnings) == 0 {
		t.Fatalf("want warnings: list=%v search=%v", l.Warnings, s.Warnings)
	}
}

func TestDiffDoesNotReportAnUnreadableDirectoryAsRemoved(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read everything")
	}
	e := newEnv(t)
	e.put("l/locked/f.txt", "x")
	e.put("l/same.txt", "s")
	e.put("r/locked/f.txt", "x")
	e.put("r/same.txt", "s")
	locked := filepath.Join(e.root, "l", "locked")
	os.Chmod(locked, 0)
	t.Cleanup(func() { os.Chmod(locked, 0o755) })
	r := e.c.Call("filesystem_diff", map[string]any{"left": "l", "right": "r"})
	if r.Success || !r.HasError(contract.PermissionDenied) || strings.Contains(string(r.Data), "locked/f.txt") {
		t.Fatalf("an unreadable side must be an error, not a removal: %s %+v", r.Data, r.Errors)
	}
}
