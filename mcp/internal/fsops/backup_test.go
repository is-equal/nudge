package fsops_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/is-equal/nudge/mcp/internal/contract"
	"github.com/is-equal/nudge/mcp/internal/fsops"
)

func TestBackupAndRestoreRoundTripWithAnUndoBackup(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("dir/a.txt", "A1")
	e.put("dir/sub/b.txt", "B1")
	cb := e.c.Call("filesystem_create_backup", map[string]any{"paths": []any{"dir", "later.txt"}, "label": "before work"})
	id := decode[struct {
		ID    string `json:"backup_id"`
		Files int    `json:"files"`
	}](t, cb)
	if !cb.Success || !strings.HasPrefix(id.ID, "bk_") || id.Files != 2 {
		t.Fatalf("create: %+v %s", cb.Errors, cb.Data)
	}
	e.put("dir/a.txt", "A2")
	e.put("dir/extra.txt", "extra")
	os.Remove(filepath.Join(e.root, "dir/sub/b.txt"))
	e.put("later.txt", "created after the backup")

	rr := e.c.Call("filesystem_restore_backup", map[string]any{"backup_id": id.ID})
	undo := decode[struct {
		Undo string `json:"undo_backup_id"`
	}](t, rr).Undo
	if !rr.Success || undo == "" || undo == id.ID {
		t.Fatalf("restore: %+v", rr.Errors)
	}
	if e.get("dir/a.txt") != "A1" || e.get("dir/sub/b.txt") != "B1" || e.exists("dir/extra.txt") || e.exists("later.txt") {
		t.Fatal("the restore did not return the saved state")
	}
	if ur := e.c.Call("filesystem_restore_backup", map[string]any{"backup_id": undo}); !ur.Success || e.get("dir/a.txt") != "A2" || e.get("later.txt") != "created after the backup" {
		t.Fatalf("undo: %+v", ur.Errors)
	}
}

func TestRestoreCanTakeAPartOfTheBackup(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "A1")
	e.put("b.txt", "B1")
	id := decode[struct {
		ID string `json:"backup_id"`
	}](t, e.c.Call("filesystem_create_backup", map[string]any{"paths": []any{"a.txt", "b.txt"}})).ID
	e.put("a.txt", "A2")
	e.put("b.txt", "B2")
	if r := e.c.Call("filesystem_restore_backup", map[string]any{"backup_id": id, "paths": []any{"a.txt"}}); !r.Success || e.get("a.txt") != "A1" || e.get("b.txt") != "B2" {
		t.Fatalf("got %+v", r.Errors)
	}
}

func TestApplyBackupLetsThePersonUndoTheWholeCall(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "one\n")
	_, d := e.apply(changes(ch("op", "write", "path", "a.txt", "content", "two\n", "expected_sha256", sum("one\n")), ch("op", "write", "path", "n/new.txt", "content", "n")))
	if e.get("a.txt") != "two\n" {
		t.Fatal("apply did not write")
	}
	if r := e.c.Call("filesystem_restore_backup", map[string]any{"backup_id": d.BackupID}); !r.Success || e.get("a.txt") != "one\n" || e.exists("n") {
		t.Fatalf("restore: %+v", r.Errors)
	}
}

func TestRestoreRejectsAManifestWithAPathOutsideTheRoot(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "A1")
	id := decode[struct {
		ID string `json:"backup_id"`
	}](t, e.c.Call("filesystem_create_backup", map[string]any{"paths": []any{"a.txt"}})).ID
	manifest := filepath.Join(e.backupDir(), id, "manifest.json")
	body, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	for name, rel := range map[string]string{"dot dot": "../outside/evil.txt", "absolute": filepath.Join(e.outside, "evil.txt")} {
		tampered := strings.Replace(string(body), `"rel": "a.txt"`, `"rel": "`+rel+`"`, 1)
		if err := os.WriteFile(manifest, []byte(tampered), 0o600); err != nil {
			t.Fatal(err)
		}
		r := e.c.Call("filesystem_restore_backup", map[string]any{"backup_id": id})
		if r.Success || !r.HasError(contract.PathNotAllowed) {
			t.Fatalf("%s: want PATH_NOT_ALLOWED: %+v", name, r.Errors)
		}
		if _, err := os.Stat(filepath.Join(e.outside, "evil.txt")); err == nil {
			t.Fatalf("%s: a file was written outside the root", name)
		}
	}
}

func TestRestoreRejectsAStoredFileThatDoesNotMatchItsHash(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "A1")
	id := decode[struct {
		ID string `json:"backup_id"`
	}](t, e.c.Call("filesystem_create_backup", map[string]any{"paths": []any{"a.txt"}})).ID
	if err := os.WriteFile(filepath.Join(e.backupDir(), id, "blobs", "0"), []byte("tampered"), 0o600); err != nil {
		t.Fatal(err)
	}
	e.put("a.txt", "A2")
	if r := e.c.Call("filesystem_restore_backup", map[string]any{"backup_id": id}); r.Success || !r.HasError(contract.InvalidState) || e.get("a.txt") != "A2" {
		t.Fatalf("a tampered blob must be refused with INVALID_STATE: %+v", r.Errors)
	}
}

func TestListBackupsShowsTheNewestFirstAndKeepsOnlyTheConfiguredNumber(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withOptions(fsops.Options{BackupKeep: 2, BackupMaxAge: time.Nanosecond}))
	e.put("a.txt", "A")
	var ids []string
	for _, label := range []string{"one", "two", "three"} {
		id := decode[struct {
			ID string `json:"backup_id"`
		}](t, e.c.Call("filesystem_create_backup", map[string]any{"paths": []any{"a.txt"}, "label": label})).ID
		ids = append(ids, id)
	}
	d := decode[struct {
		Backups []struct {
			ID    string `json:"backup_id"`
			Label string `json:"label"`
		} `json:"backups"`
	}](t, e.c.Call("filesystem_list_backups", map[string]any{}))
	if len(d.Backups) != 2 || d.Backups[0].Label != "three" || d.Backups[1].Label != "two" {
		t.Fatalf("got %+v", d.Backups)
	}
	if r := e.c.Call("filesystem_restore_backup", map[string]any{"backup_id": ids[0]}); r.Success || !r.HasError(contract.ResourceNotFound) {
		t.Fatalf("the pruned backup must be gone: %+v", r.Errors)
	}
}

func TestBackupOfAPathOutsideTheRootIsRefused(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	r := e.c.Call("filesystem_create_backup", map[string]any{"paths": []any{"../outside"}})
	if r.Success || !r.HasError(contract.PathNotAllowed) {
		t.Fatalf("want PATH_NOT_ALLOWED: %+v", r.Errors)
	}
}

func TestReadProfileListsOnlyTheReadOnlyTools(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withConfig(func(c *contract.Config) { c.Profile = "read" }))
	var names []string
	for _, tool := range e.c.Tools() {
		if !tool.Annotations.ReadOnlyHint {
			t.Errorf("%s is not read-only", tool.Name)
		}
		names = append(names, tool.Name)
	}
	if len(names) != 7 {
		t.Fatalf("want the 7 read-only tools, got %v", names)
	}
	if r := e.c.Call("filesystem_list_backups", map[string]any{}); !r.Success {
		t.Fatalf("listing without a state directory must work: %+v", r.Errors)
	}
	if _, err := os.Stat(e.state); err == nil {
		t.Fatal("a read-only server must not create its state directory")
	}
}

func TestTheWriteProfileListsTenToolsAndMarksTheDestructiveOnes(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	destructive := map[string]bool{}
	for _, tool := range e.c.Tools() {
		if tool.Annotations.DestructiveHint != nil && *tool.Annotations.DestructiveHint {
			destructive[tool.Name] = true
		}
	}
	if len(e.c.Tools()) != 10 || !destructive["filesystem_apply_changes"] || !destructive["filesystem_restore_backup"] || len(destructive) != 2 {
		t.Fatalf("tools=%d destructive=%v", len(e.c.Tools()), destructive)
	}
}

func TestRestoreWritesOnlyPermissionBitsFromAManifest(t *testing.T) {
	t.Parallel()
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
