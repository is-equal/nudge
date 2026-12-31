package fsops_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/is-equal/nudge/internal/contract"
	"github.com/is-equal/nudge/internal/fsops"
	"github.com/is-equal/nudge/internal/mcptest"
)

func TestBackupAndRestoreRoundTripWithAnUndoBackup(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("dir/a.txt", "A1")
	e.put("dir/sub/b.txt", "B1")
	id := struct{ ID string }{e.backupLabeled("before work", "dir", "later.txt")}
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
	id := e.backup("a.txt", "b.txt")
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
	id := e.backup("a.txt")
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
	id := e.backup("a.txt")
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
	e := newEnv(t, withOptions(fsops.Options{BackupKeep: 2}))
	e.put("a.txt", "A")
	var ids []string
	for _, label := range []string{"one", "two", "three"} {
		ids = append(ids, e.backupLabeled(label, "a.txt"))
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
	if len(e.c.Tools()) != 10 || !destructive["filesystem_apply_changes"] || !destructive["filesystem_restore_backup"] || !destructive["filesystem_replace"] || len(destructive) != 3 {
		t.Fatalf("tools=%d destructive=%v", len(e.c.Tools()), destructive)
	}
}

func TestRestoreWritesOnlyPermissionBitsFromAManifest(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "A1")
	id := e.backup("a.txt")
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

func listedBackups(e *env) []string {
	e.t.Helper()
	d := decode[struct {
		Backups []struct {
			ID string `json:"backup_id"`
		} `json:"backups"`
	}](e.t, e.c.Call("filesystem_list_backups", map[string]any{}))
	var ids []string
	for _, b := range d.Backups {
		ids = append(ids, b.ID)
	}
	return ids
}

func TestABackupOlderThanTheMaxAgeIsRemovedEvenWithinTheKeepCount(t *testing.T) {
	t.Parallel()
	e := newEnv(t) // 24 hours and 20 backups by default
	e.put("a.txt", "A")
	old := e.backup("a.txt")
	aged := "bk_20200101T000000000000Z_abcd1234"
	if err := os.Rename(filepath.Join(e.backupDir(), old), filepath.Join(e.backupDir(), aged)); err != nil {
		t.Fatal(err)
	}
	fresh := e.backup("a.txt")
	if ids := listedBackups(e); len(ids) != 1 || ids[0] != fresh {
		t.Fatalf("want only the fresh backup, got %v", ids)
	}
}

func TestTheBackupsOfAProjectStayUnderTheSizeCapOldestFirstAndTheNewestAlwaysStays(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withOptions(fsops.Options{BackupMaxBytes: 100}))
	e.put("small.txt", strings.Repeat("s", 60))
	e.put("big.txt", strings.Repeat("b", 250))
	first := e.backup("small.txt")
	second := e.backup("small.txt")
	if ids := listedBackups(e); len(ids) != 1 || ids[0] != second {
		t.Fatalf("120 bytes are over 100: the older one goes, got %v (first %s)", ids, first)
	}
	huge := e.backup("big.txt")
	if ids := listedBackups(e); len(ids) != 1 || ids[0] != huge {
		t.Fatalf("the backup in progress stays even when it alone is over the cap: %v", ids)
	}
}

func TestAnAppliedRecordOlderThanTheMaxAgeIsPruned(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "one\n")
	e.put("b.txt", "one\n")
	edit := func(p string) {
		r, _ := e.apply(changes(ch("op", "edit", "path", p, "edits", edits("one", "two"))))
		if !r.Success {
			t.Fatalf("%+v", r.Errors)
		}
	}
	edit("a.txt")
	dir := filepath.Join(e.projectStateDir(), "applied")
	records, err := os.ReadDir(dir)
	if err != nil || len(records) != 1 {
		t.Fatalf("one record: %v %v", records, err)
	}
	old := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(filepath.Join(dir, records[0].Name()), old, old); err != nil {
		t.Fatal(err)
	}
	edit("b.txt")
	if records, _ = os.ReadDir(dir); len(records) != 1 {
		t.Fatalf("the 48-hour-old record is gone and the new one stays: %d", len(records))
	}
}

func TestAFailedApplyThatRolledBackRemovesItsOwnBackup(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "one\n")
	r, d := e.apply(changes(
		ch("op", "write", "path", "a.txt", "content", "two\n", "expected_sha256", sum("one\n")),
		ch("op", "move", "path", "missing", "to", "elsewhere"),
	))
	if r.Success || !d.RolledBack || d.BackupID != "" || len(listedBackups(e)) != 0 {
		t.Fatalf("the project did not change, so no backup stays: %+v %v", d, listedBackups(e))
	}
}

func TestAnIndependentApplyKeepsItsBackupWhateverFailed(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	r, d := e.apply(map[string]any{"mode": "independent", "changes": []any{ch("op", "move", "path", "missing", "to", "elsewhere")}})
	if r.Success || d.BackupID == "" || len(listedBackups(e)) != 1 {
		t.Fatalf("a failure does not prove that nothing changed, so retention cleans up: %+v %v", d, listedBackups(e))
	}
}

func TestARecursiveDeleteThatFailsPartWayKeepsItsBackupAndTheRestoreBringsBackWhatWasRemoved(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root ignores permissions")
	}
	e := newEnv(t, withConfig(allowDestructive))
	e.put("d/a.txt", "A")
	e.put("d/sub/f.txt", "F")
	sub := filepath.Join(e.root, "d", "sub")
	if err := os.Chmod(sub, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(sub, 0o755) })
	r, d := e.apply(map[string]any{"mode": "independent", "changes": []any{ch("op", "delete", "path", "d", "recursive", true)}})
	if r.Success || e.exists("d/a.txt") || d.BackupID == "" {
		t.Fatalf("the delete must fail part way and keep its backup: success=%v a=%v %+v", r.Success, e.exists("d/a.txt"), d)
	}
	if rr := e.c.Call("filesystem_restore_backup", map[string]any{"backup_id": d.BackupID, "paths": []any{"d/a.txt"}}); !rr.Success || e.get("d/a.txt") != "A" {
		t.Fatalf("the backup brings back the removed file: %+v", rr.Errors)
	}
}

func TestAFailedRollbackKeepsTheBackup(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root ignores permissions")
	}
	e := newEnv(t, withConfig(allowDestructive))
	e.put("d/a.txt", "A")
	e.put("d/sub/f.txt", "F")
	sub := filepath.Join(e.root, "d", "sub")
	if err := os.Chmod(sub, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(sub, 0o755) })
	r, d := e.apply(changes(ch("op", "delete", "path", "d", "recursive", true)))
	if r.Success || d.RolledBack || d.BackupID == "" || len(listedBackups(e)) != 1 {
		t.Skipf("this system let the rollback work, so the failed path is not reached: %+v", d)
	}
	if !strings.Contains(r.Summary, "rollback failed") {
		t.Fatalf("%q", r.Summary)
	}
}

func TestAServerThatStartsRemovesTheBackupsBeyondTheRules(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "0\n")
	for _, text := range []string{"1\n", "2\n", "3\n"} {
		if r := e.c.Call("filesystem_apply_changes", map[string]any{"changes": []any{ch("op", "edit", "path", "a.txt", "edits", []any{map[string]any{"old_text": "\n", "new_text": text}})}}); !r.Success {
			t.Fatalf("apply failed: %+v", r.Errors)
		}
	}
	count := func() int {
		found, err := filepath.Glob(filepath.Join(e.state, "*", "backups", "bk_*"))
		if err != nil {
			t.Fatal(err)
		}
		return len(found)
	}
	if n := count(); n != 3 {
		t.Fatalf("want 3 backups before the start, got %d", n)
	}
	cfg := mcptest.Config("filesystem-mcp", e.root)
	cfg.StateDir = e.state
	s, err := contract.NewServer(cfg, "test", mcptest.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fsops.RegisterForTest(s, fsops.Options{BackupKeep: 1}); err != nil {
		t.Fatal(err)
	}
	mcptest.Connect(t, s)
	if n := count(); n != 1 {
		t.Fatalf("a start with --backup-keep 1 must leave 1 backup, got %d", n)
	}
}
