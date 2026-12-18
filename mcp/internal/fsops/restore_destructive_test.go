package fsops_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/is-equal/nudge/mcp/internal/contract"
)

func TestRestoreOfOnePathCannotDeleteATreeWithoutAllowDestructive(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("keep/a.txt", "precious\n")
	e.put("keep/sub/b.txt", "precious\n")
	r, d := e.apply(changes(ch("op", "move", "path", "keep", "to", "gone")))
	if !r.Success {
		t.Fatalf("move: %+v", r.Errors)
	}
	r = e.c.Call("filesystem_restore_backup", map[string]any{"backup_id": d.BackupID, "paths": []string{"gone"}})
	if r.Success || !r.HasError(contract.AuthorizationRequired) || e.get("gone/a.txt") != "precious\n" || e.exists("keep") {
		t.Fatalf("want AUTHORIZATION_REQUIRED and no change: %+v", r.Errors)
	}
}

func TestRestoreOfTheWholeBackupStillUndoesAMoveWithoutAllowDestructive(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("keep/a.txt", "precious\n")
	_, d := e.apply(changes(ch("op", "move", "path", "keep", "to", "gone")))
	r := e.c.Call("filesystem_restore_backup", map[string]any{"backup_id": d.BackupID})
	if !r.Success || e.get("keep/a.txt") != "precious\n" || e.exists("gone") {
		t.Fatalf("the undo of an apply needs no flag: %+v", r.Errors)
	}
}

func moveIntoBackedUpAbsentPath(t *testing.T, e *env) string {
	t.Helper()
	e.put("src/a.txt", "A")
	e.put("src/sub/b.txt", "B")
	id := decode[struct {
		ID string `json:"backup_id"`
	}](t, e.c.Call("filesystem_create_backup", map[string]any{"paths": []any{"trash"}})).ID
	if r, _ := e.apply(changes(ch("op", "move", "path", "src", "to", "trash"))); !r.Success {
		t.Fatalf("the move needs no flag: %+v", r.Errors)
	}
	return id
}

func TestRestoreCannotDeleteATreeThatADirectDeleteWouldRefuse(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := moveIntoBackedUpAbsentPath(t, e)
	if r, _ := e.apply(changes(ch("op", "delete", "path", "trash", "recursive", true))); r.Success || !r.HasError(contract.AuthorizationRequired) {
		t.Fatalf("a direct recursive delete must need the flag: %+v", r.Errors)
	}
	r := e.c.Call("filesystem_restore_backup", map[string]any{"backup_id": id})
	if r.Success || !r.HasError(contract.AuthorizationRequired) || !r.Errors[0].UserAction {
		t.Fatalf("want AUTHORIZATION_REQUIRED: %+v", r.Errors)
	}
	if e.get("trash/sub/b.txt") != "B" {
		t.Fatal("the tree must still be there")
	}
}

func TestRestoreMayDeleteATreeWhenTheServerAllowsDestructiveActions(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withConfig(allowDestructive))
	id := moveIntoBackedUpAbsentPath(t, e)
	r := e.c.Call("filesystem_restore_backup", map[string]any{"backup_id": id})
	if !r.Success || e.exists("trash") {
		t.Fatalf("with the flag the restore removes trash: %+v", r.Errors)
	}
}

func TestRestoreThatTrimsATreeFromARestoredDirectoryNeedsTheFlagToo(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("d/keep.txt", "k")
	id := decode[struct {
		ID string `json:"backup_id"`
	}](t, e.c.Call("filesystem_create_backup", map[string]any{"paths": []any{"d"}})).ID
	e.put("d/extra/deep/f.txt", "f")
	r := e.c.Call("filesystem_restore_backup", map[string]any{"backup_id": id})
	if r.Success || !r.HasError(contract.AuthorizationRequired) || e.get("d/extra/deep/f.txt") != "f" {
		t.Fatalf("want AUTHORIZATION_REQUIRED and the tree kept: %+v", r.Errors)
	}
}

func TestRestoreOfFilesAndEmptyDirectoriesNeedsNoFlag(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "one")
	id := decode[struct {
		ID string `json:"backup_id"`
	}](t, e.c.Call("filesystem_create_backup", map[string]any{"paths": []any{"a.txt", "made.txt", "emptydir"}})).ID
	e.put("a.txt", "two")
	e.put("made.txt", "m")
	if err := os.Mkdir(filepath.Join(e.root, "emptydir"), 0o755); err != nil {
		t.Fatal(err)
	}
	r := e.c.Call("filesystem_restore_backup", map[string]any{"backup_id": id})
	if !r.Success || e.get("a.txt") != "one" || e.exists("made.txt") || e.exists("emptydir") {
		t.Fatalf("%+v", r.Errors)
	}
}

func TestUndoOfAnApplyNeedsNoFlagUntilSomeoneChangesWhatItCreated(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, first := e.apply(changes(ch("op", "mkdir", "path", "made")))
	e.put("src/a.txt", "A")
	if r, _ := e.apply(changes(ch("op", "move", "path", "src", "to", "made/src"))); !r.Success {
		t.Fatalf("%+v", r.Errors)
	}
	r := e.c.Call("filesystem_restore_backup", map[string]any{"backup_id": first.BackupID})
	if r.Success || !r.HasError(contract.AuthorizationRequired) || e.get("made/src/a.txt") != "A" {
		t.Fatalf("the directory changed after its apply, so removing it needs the flag: %+v", r.Errors)
	}
}
