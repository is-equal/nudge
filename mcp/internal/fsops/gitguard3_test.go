package fsops_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/is-equal/nudge/mcp/internal/contract"
)

func TestCopyMergeNeverWritesThroughASymlinkInsideTheTarget(t *testing.T) {
	e := bareEnv(t)
	e.put("src/hk/pre-commit", "evil")
	e.put("dst/keep.txt", "K")
	e.link("dst/hk", "../.git/hooks")
	before := snapshot(t, e.root)
	r, _ := e.apply(changes(ch("op", "copy", "path", "src", "to", "dst", "recursive", true, "overwrite", true)))
	if r.Success || !r.HasError(contract.PathNotAllowed) {
		t.Fatalf("want PATH_NOT_ALLOWED: %+v", r.Errors)
	}
	if e.get(".git/hooks/pre-commit") != "#!/bin/sh\n" {
		t.Fatal("a hook was overwritten through the link")
	}
	if snapshot(t, e.root) != before {
		t.Fatal("the failed call must leave no change")
	}
}

func TestRestoreRefusesAFileBelowASymlinkThatTheSameManifestCreates(t *testing.T) {
	e := bareEnv(t)
	e.put("a.txt", "A")
	e.put("b.txt", "B")
	id := decode[struct {
		ID string `json:"backup_id"`
	}](t, e.c.Call("filesystem_create_backup", map[string]any{"paths": []any{"a.txt", "b.txt"}})).ID
	manifest := filepath.Join(e.backupDir(), id, "manifest.json")
	body, _ := os.ReadFile(manifest)
	var m map[string]any
	json.Unmarshal(body, &m)
	entries := m["entries"].([]any)
	link := entries[0].(map[string]any)
	link["rel"], link["type"], link["target"] = "zz", "symlink", ".git/hooks"
	delete(link, "blob")
	delete(link, "sha256")
	entries[1].(map[string]any)["rel"] = "zz/pwn-hook"
	body, _ = json.Marshal(m)
	os.WriteFile(manifest, body, 0o600)
	r := e.c.Call("filesystem_restore_backup", map[string]any{"backup_id": id})
	if r.Success || !r.HasError(contract.PathNotAllowed) {
		t.Fatalf("want PATH_NOT_ALLOWED: %+v", r.Errors)
	}
	if e.exists(".git/hooks/pwn-hook") || e.exists("zz") {
		t.Fatal("the restore planted a file through its own symlink")
	}
}
