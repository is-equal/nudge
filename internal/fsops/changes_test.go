package fsops_test

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/is-equal/nudge/internal/contract"
)

func edits(old, new string, all ...bool) []any {
	e := map[string]any{"old_text": old, "new_text": new}
	if len(all) > 0 {
		e["replace_all"] = all[0]
	}
	return []any{e}
}

func TestEditReplacesATextThatOccursOnce(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "alpha\r\nbeta\r\ngamma")
	r, d := e.apply(changes(ch("op", "edit", "path", "a.txt", "edits", edits("beta", "BETA"))))
	if !r.Success || d.BackupID == "" || e.get("a.txt") != "alpha\r\nBETA\r\ngamma" {
		t.Fatalf("edit must keep the line endings and the missing final newline: %q %+v", e.get("a.txt"), r.Errors)
	}
}

func TestEditWithMultilineTextKeepsCRLF(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "one\r\ntwo\r\nthree\r\n")
	r, _ := e.apply(changes(ch("op", "edit", "path", "a.txt", "edits", edits("one\ntwo", "1\n2"))))
	if !r.Success || e.get("a.txt") != "1\r\n2\r\nthree\r\n" {
		t.Fatalf("got %q %+v", e.get("a.txt"), r.Errors)
	}
}

func TestEditFailsWhenTheTextIsMissingOrAmbiguous(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "x y x\n")
	r, _ := e.apply(changes(ch("op", "edit", "path", "a.txt", "edits", edits("zzz", "q"))))
	if r.Success || !r.HasError(contract.ContentMismatch) {
		t.Fatalf("want CONTENT_MISMATCH: %+v", r.Errors)
	}
	r, _ = e.apply(changes(ch("op", "edit", "path", "a.txt", "edits", edits("x", "q"))))
	if r.Success || !r.HasError(contract.AmbiguousTarget) || e.get("a.txt") != "x y x\n" {
		t.Fatalf("want AMBIGUOUS_TARGET and no change: %+v", r.Errors)
	}
	r, _ = e.apply(changes(ch("op", "edit", "path", "a.txt", "edits", edits("x", "q", true))))
	if !r.Success || e.get("a.txt") != "q y q\n" {
		t.Fatalf("replace_all must replace every occurrence: %q", e.get("a.txt"))
	}
}

func TestChangeWithAWrongExpectedHashFailsAndLeavesTheFile(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "one\n")
	r, _ := e.apply(changes(ch("op", "write", "path", "a.txt", "content", "two\n", "expected_sha256", sum("other\n"))))
	if r.Success || !r.HasError(contract.ConcurrentModification) || e.get("a.txt") != "one\n" {
		t.Fatalf("want CONCURRENT_MODIFICATION: %+v", r.Errors)
	}
	r, _ = e.apply(changes(ch("op", "write", "path", "a.txt", "content", "two\n", "expected_sha256", sum("one\n"))))
	if !r.Success || e.get("a.txt") != "two\n" {
		t.Fatalf("a matching hash must pass: %+v", r.Errors)
	}
}

func TestAFieldThatDoesNotBelongToTheOpIsRejectedWithTheChangeIndex(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	r, _ := e.apply(changes(ch("op", "mkdir", "path", "d"), ch("op", "write", "path", "x", "content", "c", "to", "y")))
	if r.Success || !r.HasError(contract.InvalidArgument) || e.exists("d") {
		t.Fatalf("want INVALID_ARGUMENT and no change: %+v", r.Errors)
	}
	if msg := r.Errors[0].Message; msg[:8] != "change 1" {
		t.Fatalf("the message must name the change index: %q", msg)
	}
}

func TestPreviewWritesNothingAndReportsEveryChange(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "one\ntwo\n")
	e.put("old/x.txt", "x")
	before := snapshot(t, e.root)
	r := e.c.Call("filesystem_preview_changes", map[string]any{"detail": "diff", "changes": []any{
		ch("op", "edit", "path", "a.txt", "edits", edits("two", "2")),
		ch("op", "write", "path", "new/b.txt", "content", "b\n"),
		ch("op", "move", "path", "old", "to", "moved"),
		ch("op", "delete", "path", "a.txt"),
		ch("op", "edit", "path", "missing.txt", "edits", edits("a", "b")),
	}})
	d := decode[struct {
		Token  string `json:"state_token"`
		Would  bool   `json:"would_succeed"`
		Change []struct {
			Change    string `json:"change"`
			Diff      string `json:"diff"`
			Before    string `json:"sha256_before"`
			Risks     []string
			Conflicts []struct{ Code contract.Code }
		} `json:"changes"`
	}](t, r)
	if snapshot(t, e.root) != before {
		t.Fatal("the preview changed the disk")
	}
	if !r.Success || d.Token == "" || d.Would || len(d.Change) != 5 {
		t.Fatalf("unexpected preview: %+v", d)
	}
	if d.Change[0].Change != "modified" || d.Change[0].Diff == "" || d.Change[0].Before != sum("one\ntwo\n") {
		t.Fatalf("edit preview: %+v", d.Change[0])
	}
	if d.Change[1].Change != "created" || d.Change[2].Change != "moved" || d.Change[3].Change != "deleted" || len(d.Change[3].Risks) == 0 {
		t.Fatalf("other previews: %+v", d.Change)
	}
	if len(d.Change[4].Conflicts) != 1 || d.Change[4].Conflicts[0].Code != contract.ResourceNotFound {
		t.Fatalf("the missing file must be a conflict: %+v", d.Change[4])
	}
}

func TestPreviewSeesTheEffectOfEarlierChangesInTheSameBatch(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	r := e.c.Call("filesystem_preview_changes", changes(
		ch("op", "write", "path", "a.txt", "content", "hello\n"),
		ch("op", "edit", "path", "a.txt", "edits", edits("hello", "bye")),
	))
	d := decode[struct {
		Would bool `json:"would_succeed"`
	}](t, r)
	if !r.Success || !d.Would || e.exists("a.txt") {
		t.Fatalf("an edit after a write of the same file must preview as valid: %+v %s", r.Errors, r.Data)
	}
}

func TestApplyWithAnOldStateTokenFailsBeforeAnyChange(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "one\n")
	p := e.c.Call("filesystem_preview_changes", changes(ch("op", "write", "path", "a.txt", "content", "two\n")))
	token := decode[struct {
		T string `json:"state_token"`
	}](t, p).T
	e.put("a.txt", "changed by someone else\n")
	args := changes(ch("op", "write", "path", "a.txt", "content", "two\n"))
	args["state_token"] = token
	r, _ := e.apply(args)
	if r.Success || !r.HasError(contract.ConcurrentModification) || e.get("a.txt") != "changed by someone else\n" {
		t.Fatalf("want CONCURRENT_MODIFICATION: %+v", r.Errors)
	}
}

func TestApplyWithTheCurrentStateTokenSucceeds(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "one\n")
	args := changes(ch("op", "write", "path", "a.txt", "content", "two\n", "expected_sha256", sum("one\n")))
	p := e.c.Call("filesystem_preview_changes", args)
	args["state_token"] = decode[struct {
		T string `json:"state_token"`
	}](t, p).T
	if r, _ := e.apply(args); !r.Success || e.get("a.txt") != "two\n" {
		t.Fatalf("got %+v", r.Errors)
	}
}

func TestAllOrNothingRollsBackWhenALaterChangeIsRefusedByPolicy(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "one\n")
	e.put("keep/k.txt", "k")
	before := snapshot(t, e.root)
	r, d := e.apply(changes(
		ch("op", "write", "path", "a.txt", "content", "two\n", "expected_sha256", sum("one\n")),
		ch("op", "write", "path", "new/dir/b.txt", "content", "b"),
		ch("op", "delete", "path", "keep", "recursive", true),
		ch("op", "edit", "path", "a.txt", "edits", edits("not there", "x")),
	))
	if !d.RolledBack || r.Success || !r.HasError(contract.AuthorizationRequired) {
		t.Fatalf("want a rollback: %+v %+v", r.Errors, d)
	}
	if snapshot(t, e.root) != before {
		t.Fatal("the rollback did not restore the earlier state")
	}
}

func TestAllOrNothingRollbackRestoresWrittenFilesAndRemovesCreatedOnes(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "one\n")
	before := snapshot(t, e.root)
	r, d := e.apply(changes(
		ch("op", "write", "path", "a.txt", "content", "two\n", "expected_sha256", sum("one\n")),
		ch("op", "write", "path", "new/dir/b.txt", "content", "b"),
		ch("op", "move", "path", "missing", "to", "elsewhere"),
	))
	if r.Success || !d.RolledBack || !r.HasError(contract.ResourceNotFound) {
		t.Fatalf("want a rollback after RESOURCE_NOT_FOUND: %+v %+v", r.Errors, d)
	}
	if d.Results[0].Success || d.Results[0].Change != "rolled_back" {
		t.Fatalf("earlier results must show the rollback: %+v", d.Results)
	}
	if snapshot(t, e.root) != before {
		t.Fatalf("the rollback did not restore the state:\n%s\n---\n%s", before, snapshot(t, e.root))
	}
}

func TestIndependentModeKeepsTheGoodChangesAndReportsEachFailure(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "one\n")
	r, d := e.apply(map[string]any{"mode": "independent", "changes": []any{
		ch("op", "write", "path", "b.txt", "content", "b"),
		ch("op", "edit", "path", "a.txt", "edits", edits("zzz", "y")),
		ch("op", "mkdir", "path", "dir"),
	}})
	if r.Success || d.RolledBack || !r.HasError(contract.ContentMismatch) {
		t.Fatalf("want success false with a per-item code: %+v", r.Errors)
	}
	if !d.Results[0].Success || d.Results[1].Success || d.Results[1].ErrorCode != contract.ContentMismatch || !d.Results[2].Success {
		t.Fatalf("unexpected results: %+v", d.Results)
	}
	if e.get("b.txt") != "b" || !e.exists("dir") {
		t.Fatal("the good changes must stay")
	}
}

func TestMoveAndCopyRefuseToReplaceATargetUnlessOverwriteIsSet(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "A")
	e.put("b.txt", "B")
	for _, op := range []string{"move", "copy"} {
		r, _ := e.apply(changes(ch("op", op, "path", "a.txt", "to", "b.txt")))
		if r.Success || !r.HasError(contract.ResourceAlreadyExists) || e.get("b.txt") != "B" {
			t.Fatalf("%s: want RESOURCE_ALREADY_EXISTS: %+v", op, r.Errors)
		}
	}
	if r, _ := e.apply(changes(ch("op", "copy", "path", "a.txt", "to", "b.txt", "overwrite", true))); !r.Success || e.get("b.txt") != "A" || e.get("a.txt") != "A" {
		t.Fatalf("copy with overwrite: %+v", r.Errors)
	}
	e.put("b.txt", "B")
	if r, _ := e.apply(changes(ch("op", "move", "path", "a.txt", "to", "b.txt", "overwrite", true))); !r.Success || e.get("b.txt") != "A" || e.exists("a.txt") {
		t.Fatalf("move with overwrite: %+v", r.Errors)
	}
}

func TestCopyOfADirectoryNeedsRecursiveAndMoveRenamesIt(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("src/a.txt", "A")
	e.put("src/sub/b.txt", "B")
	if r, _ := e.apply(changes(ch("op", "copy", "path", "src", "to", "dst"))); r.Success || !r.HasError(contract.InvalidState) {
		t.Fatalf("want INVALID_STATE: %+v", r.Errors)
	}
	if r, _ := e.apply(changes(ch("op", "copy", "path", "src", "to", "dst", "recursive", true))); !r.Success || e.get("dst/sub/b.txt") != "B" {
		t.Fatalf("copy: %+v", r.Errors)
	}
	if r, _ := e.apply(changes(ch("op", "move", "path", "src", "to", "moved/here"))); !r.Success || e.get("moved/here/a.txt") != "A" || e.exists("src") {
		t.Fatalf("move: %+v", r.Errors)
	}
}

func TestDeletingADirectoryWithItsContentNeedsTheDestructiveFlag(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("dir/a.txt", "A")
	r, _ := e.apply(changes(ch("op", "delete", "path", "dir", "recursive", true)))
	if r.Success || !r.HasError(contract.AuthorizationRequired) || !e.exists("dir/a.txt") {
		t.Fatalf("want AUTHORIZATION_REQUIRED: %+v", r.Errors)
	}
	if r, _ := e.apply(changes(ch("op", "delete", "path", "dir"))); r.Success || !r.HasError(contract.InvalidState) {
		t.Fatalf("a non-empty directory without recursive: %+v", r.Errors)
	}
	if r, _ := e.apply(changes(ch("op", "delete", "path", "dir/a.txt"))); !r.Success || e.exists("dir/a.txt") {
		t.Fatalf("deleting a file is allowed: %+v", r.Errors)
	}
}

func TestRecursiveDeleteWorksWithTheFlagAndCanBeRestored(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withConfig(allowDestructive))
	e.put("dir/a.txt", "A")
	e.put("dir/sub/b.txt", "B")
	r, d := e.apply(changes(ch("op", "delete", "path", "dir", "recursive", true)))
	if !r.Success || e.exists("dir") || d.BackupID == "" {
		t.Fatalf("delete: %+v", r.Errors)
	}
	if rr := e.c.Call("filesystem_restore_backup", map[string]any{"backup_id": d.BackupID}); !rr.Success || e.get("dir/sub/b.txt") != "B" {
		t.Fatalf("restore: %+v", rr.Errors)
	}
}

func TestTwoApplyCallsWithTheSameExpectedHashLetExactlyOneSucceed(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "start\n")
	var wg sync.WaitGroup
	results := make([]bool, 2)
	errs := make([]error, 2)
	for i, content := range []string{"first\n", "second\n"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// Fatal must not run outside the test goroutine, so the goroutine only records.
			r, err := e.c.TryCall(context.Background(), "filesystem_apply_changes",
				changes(ch("op", "write", "path", "a.txt", "content", content, "expected_sha256", sum("start\n"))))
			results[i], errs[i] = r.Success, err
		}()
	}
	wg.Wait()
	if errs[0] != nil || errs[1] != nil {
		t.Fatalf("calls failed: %v %v", errs[0], errs[1])
	}
	if results[0] == results[1] {
		t.Fatalf("exactly one call must succeed, got %v", results)
	}
	if got := e.get("a.txt"); got != "first\n" && got != "second\n" {
		t.Fatalf("unexpected content %q", got)
	}
}

func TestRollbackAfterMovingADirectoryWithARelativeSymlinkLosesNothing(t *testing.T) {
	t.Parallel()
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

func TestReplacingAFileWithADirectoryInOneBatchWorksAndRollsBack(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a", "file")
	before := snapshot(t, e.root)
	r, _ := e.apply(changes(ch("op", "delete", "path", "a"), ch("op", "mkdir", "path", "a/b")))
	if !r.Success || !e.exists("a/b") {
		t.Fatalf("a valid plan must not fail in the backup: %+v", r.Errors)
	}
	e.put("z.txt", "z")
	os.RemoveAll(filepath.Join(e.root, "a"))
	e.put("a", "file")
	before = snapshot(t, e.root)
	r, d := e.apply(changes(ch("op", "delete", "path", "a"), ch("op", "mkdir", "path", "a/b"), ch("op", "move", "path", "missing", "to", "m")))
	if r.Success || !d.RolledBack || snapshot(t, e.root) != before {
		t.Fatalf("the rollback must bring the file back: %+v %+v", r.Errors, d)
	}
}
