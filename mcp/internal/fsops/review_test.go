package fsops_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/is-equal/nudge/mcp/internal/contract"
	"github.com/is-equal/nudge/mcp/internal/fsops"
	"github.com/is-equal/nudge/mcp/internal/mcptest"
)

func TestFolderWithHeadAndACommondirFileIsRefusedInAnyOrderAndAcrossCalls(t *testing.T) {
	head := ch("op", "write", "path", "evil/HEAD", "content", "ref: refs/heads/main\n")
	commondir := ch("op", "write", "path", "evil/commondir", "content", "../x\n")
	for name, order := range map[string][]map[string]any{"head first": {head, commondir}, "commondir first": {commondir, head}} {
		e := newEnv(t)
		r, _ := e.apply(changes(order...))
		if r.Success || !r.HasError(contract.PathNotAllowed) || e.exists("evil/HEAD") || e.exists("evil/commondir") {
			t.Errorf("%s: want PATH_NOT_ALLOWED and nothing written: %+v", name, r.Errors)
		}
	}
	e := newEnv(t)
	e.put("evil/HEAD", "ref: refs/heads/main\n")
	if r, _ := e.apply(changes(commondir)); r.Success || !r.HasError(contract.PathNotAllowed) || e.exists("evil/commondir") {
		t.Errorf("a commondir next to an existing HEAD: %+v", r.Errors)
	}
	e = newEnv(t)
	e.put("evil/commondir", "../x\n")
	if r, _ := e.apply(changes(head)); r.Success || !r.HasError(contract.PathNotAllowed) || e.exists("evil/HEAD") {
		t.Errorf("a HEAD next to an existing commondir: %+v", r.Errors)
	}
}

func TestMovingAFolderWithHeadAndCommondirIntoPlaceIsRefused(t *testing.T) {
	e := newEnv(t)
	e.put("stage/HEAD", "ref: refs/heads/main\n")
	e.put("stage/commondir", "../x\n")
	r, _ := e.apply(changes(ch("op", "move", "path", "stage", "to", "evil")))
	if r.Success || !r.HasError(contract.PathNotAllowed) || e.exists("evil") {
		t.Fatalf("want PATH_NOT_ALLOWED: %+v", r.Errors)
	}
}

func TestFilesNamedHeadAndCommondirInSeparateFoldersAreFine(t *testing.T) {
	e := newEnv(t)
	r, _ := e.apply(changes(ch("op", "write", "path", "a/HEAD", "content", "x"), ch("op", "write", "path", "b/commondir", "content", "y")))
	if !r.Success {
		t.Fatalf("got %+v", r.Errors)
	}
}

func TestACallWaitsForTheLockOfTheFolderItWritesInEvenWhenTheRootIsNestedInAnotherRoot(t *testing.T) {
	e := newEnv(t)
	sub := filepath.Join(e.root, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeFile(filepath.Join(sub, "f"), "one\n"); err != nil {
		t.Fatal(err)
	}
	release, err := fsops.HoldWriter(sub, filepath.Join(sub, "f"), false, "")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	cfg := mcptest.Config("filesystem-mcp", sub)
	cfg.StateDir, cfg.Timeout = filepath.Join(e.base, "state2"), 300*time.Millisecond
	s, err := contract.NewServer(cfg, "t", mcptest.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if err := fsops.Register(s, fsops.Options{}); err != nil {
		t.Fatal(err)
	}
	r := mcptest.Connect(t, s).Call("filesystem_apply_changes", changes(ch("op", "write", "path", "f", "content", "two\n", "expected_sha256", sum("one\n"))))
	if r.Success || !r.HasError(contract.OperationTimeout) {
		t.Fatalf("want OPERATION_TIMEOUT while the folder is locked: %+v", r.Errors)
	}
}

func TestTheSameRootGivenTwiceDoesNotDeadlockTheWrites(t *testing.T) {
	e := newEnv(t)
	upper := filepath.Join(e.base, "ROOT")
	if _, err := os.Stat(upper); err != nil {
		t.Skip("case-sensitive disk: the same folder has one name only")
	}
	cfg := mcptest.Config("filesystem-mcp", e.root, upper)
	cfg.StateDir, cfg.Timeout = filepath.Join(e.base, "state3"), 2*time.Second
	s, err := contract.NewServer(cfg, "t", mcptest.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if err := fsops.Register(s, fsops.Options{}); err != nil {
		t.Fatal(err)
	}
	r := mcptest.Connect(t, s).Call("filesystem_apply_changes", changes(ch("op", "write", "path", filepath.Join(e.root, "n.txt"), "content", "x")))
	if !r.Success || e.get("n.txt") != "x" {
		t.Fatalf("want a write: %+v", r.Errors)
	}
}

func TestRestoreOfOnePathCannotDeleteATreeWithoutAllowDestructive(t *testing.T) {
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
	e := newEnv(t)
	e.put("keep/a.txt", "precious\n")
	_, d := e.apply(changes(ch("op", "move", "path", "keep", "to", "gone")))
	r := e.c.Call("filesystem_restore_backup", map[string]any{"backup_id": d.BackupID})
	if !r.Success || e.get("keep/a.txt") != "precious\n" || e.exists("gone") {
		t.Fatalf("the undo of an apply needs no flag: %+v", r.Errors)
	}
}

func TestEditIsNotUnchangedWhenAnotherWriterChangedTheTextTheEditMeantToRemove(t *testing.T) {
	e := newEnv(t)
	orig := "if ok {\n  debug()\n  run()\n}\nrun()\n"
	other := "if ok {\n  trace()\n  run()\n}\nrun()\n"
	e.put("a.go", other)
	r, _ := e.apply(changes(ch("op", "edit", "path", "a.go", "expected_sha256", sum(orig),
		"edits", []any{map[string]any{"old_text": "  debug()\n  run()\n", "new_text": "  run()\n"}})))
	if r.Success || !r.HasError(contract.ContentMismatch) || e.get("a.go") != other {
		t.Fatalf("want CONTENT_MISMATCH and no change: %+v", r.Errors)
	}
}

func TestRetryIsUnchangedOnlyWhileTheFileIsStillWhatThatChangeProduced(t *testing.T) {
	e := newEnv(t)
	e.put("a.txt", "alpha\nbeta\n")
	call := changes(ch("op", "edit", "path", "a.txt", "expected_sha256", sum("alpha\nbeta\n"), "edits", edits("beta", "BETA")))
	if r, _ := e.apply(call); !r.Success {
		t.Fatalf("first: %+v", r.Errors)
	}
	writeFile(filepath.Join(e.root, "a.txt"), "alpha\nBETA\nsomeone else\n")
	r, _ := e.apply(call)
	if r.Success || !r.HasError(contract.ContentMismatch) {
		t.Fatalf("another writer changed the file after the change, so the retry is a mismatch: %+v", r.Errors)
	}
}

func TestPartlyAppliedBatchOverTheResponseCapKeepsItsErrorsAndSaysNothingFailed(t *testing.T) {
	e := newEnv(t, withConfig(func(c *contract.Config) { c.MaxResponseBytes = 4096 }))
	var cs []map[string]any
	for i := 0; i < 40; i++ {
		cs = append(cs, ch("op", "write", "path", "dir_with_a_fairly_long_name/file_number_"+strings.Repeat("x", 30)+string(rune('A'+i%26))+string(rune('a'+i/26))+".txt", "content", "x"))
	}
	cs = append(cs, ch("op", "edit", "path", "missing.txt", "edits", edits("a", "b")))
	args := changes(cs...)
	args["mode"] = "independent"
	r := e.c.Call("filesystem_apply_changes", args)
	if r.Success || !r.HasError(contract.ResourceNotFound) || r.HasError(contract.ResponseTooLarge) {
		t.Fatalf("the handler's errors stay and RESPONSE_TOO_LARGE is no error: %+v", r.Errors)
	}
	if len(r.Warnings) != 1 || !strings.Contains(r.Warnings[0], "RESPONSE_TOO_LARGE") || strings.Contains(r.Warnings[0], "failed") {
		t.Fatalf("one warning that does not say the operation failed: %q", r.Warnings)
	}
	var d struct {
		BackupID string `json:"backup_id"`
		Results  []struct {
			Index     int    `json:"index"`
			Success   bool   `json:"success"`
			ErrorCode string `json:"error_code"`
		} `json:"results"`
	}
	r.DataInto(t, &d)
	if d.BackupID == "" || len(d.Results) != 41 || !d.Results[0].Success || d.Results[40].Success || d.Results[40].ErrorCode != "RESOURCE_NOT_FOUND" || d.Results[40].Index != 40 {
		t.Fatalf("data keeps the backup id and the result of each change: %s", r.Data)
	}
}

func TestLockWaitTimeoutKeepsTheMessageThatNothingWasChanged(t *testing.T) {
	e := newEnv(t, withConfig(func(c *contract.Config) { c.Timeout = 300 * time.Millisecond }))
	e.put("a.txt", "one\n")
	release := e.holdProjectLock()
	defer release()
	r, _ := e.apply(changes(ch("op", "write", "path", "a.txt", "content", "two\n", "expected_sha256", sum("one\n"))))
	if r.Success || !r.HasError(contract.OperationTimeout) || !strings.Contains(r.Errors[0].Message, "nothing was changed") {
		t.Fatalf("want the lock message: %+v", r.Errors)
	}
}
