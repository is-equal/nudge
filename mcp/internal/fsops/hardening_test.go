package fsops_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/is-equal/nudge/mcp/internal/contract"
	"github.com/is-equal/nudge/mcp/internal/fsops"
)

// --- a git directory planted piece by piece ---

// lookalike reports whether dir has HEAD, objects and refs, which is what git needs to treat it
// as a git directory and run the hooks and the config inside it.
func lookalike(dir string) bool {
	head, err1 := os.Stat(filepath.Join(dir, "HEAD"))
	objects, err2 := os.Stat(filepath.Join(dir, "objects"))
	refs, err3 := os.Stat(filepath.Join(dir, "refs"))
	return err1 == nil && err2 == nil && err3 == nil && !head.IsDir() && objects.IsDir() && refs.IsDir()
}

// pieces are the three entries of a git directory, as three separate changes.
func pieces() map[string]map[string]any {
	return map[string]map[string]any{
		"HEAD":    ch("op", "write", "path", "evil/HEAD", "content", "ref: refs/heads/main\n"),
		"objects": ch("op", "write", "path", "evil/objects/k", "content", "x"),
		"refs":    ch("op", "write", "path", "evil/refs/k", "content", "x"),
	}
}

func orders() [][3]string {
	return [][3]string{{"HEAD", "objects", "refs"}, {"HEAD", "refs", "objects"}, {"objects", "HEAD", "refs"},
		{"objects", "refs", "HEAD"}, {"refs", "HEAD", "objects"}, {"refs", "objects", "HEAD"}}
}

func TestPlantedGitDirectoryIsRefusedWhateverTheOrderOfTheWrites(t *testing.T) {
	for _, order := range orders() {
		e := newEnv(t)
		e.put("evil/config", "[core]\nfsmonitor = touch /tmp/pwned\n")
		for i, name := range order {
			r, _ := e.apply(changes(pieces()[name]))
			if i < 2 && !r.Success {
				t.Fatalf("%v: write %d (%s) is harmless alone and must pass: %+v", order, i, name, r.Errors)
			}
			if i == 2 && (r.Success || !r.HasError(contract.PathNotAllowed)) {
				t.Errorf("%v: the write that completes the git directory must be PATH_NOT_ALLOWED: %+v", order, r.Errors)
			}
		}
		if lookalike(filepath.Join(e.root, "evil")) {
			t.Errorf("%v: evil looks like a git directory", order)
		}
	}
}

func TestPlantedGitDirectoryMadeWithMkdirIsRefused(t *testing.T) {
	e := newEnv(t)
	e.put("evil/HEAD", "ref: refs/heads/main\n")
	if r, _ := e.apply(changes(ch("op", "mkdir", "path", "evil/objects"))); !r.Success {
		t.Fatalf("%+v", r.Errors)
	}
	r, _ := e.apply(changes(ch("op", "mkdir", "path", "evil/refs/heads")))
	if r.Success || !r.HasError(contract.PathNotAllowed) || lookalike(filepath.Join(e.root, "evil")) {
		t.Fatalf("mkdir that creates refs must be refused: %+v", r.Errors)
	}
}

func TestPlantedGitDirectoryInOneBatchIsRefusedAndRolledBack(t *testing.T) {
	e := newEnv(t)
	p := pieces()
	r, d := e.apply(changes(p["objects"], p["refs"], p["HEAD"]))
	if r.Success || !r.HasError(contract.PathNotAllowed) || !d.RolledBack || e.exists("evil") {
		t.Fatalf("the batch must fail and leave nothing: %+v", r.Errors)
	}
	r, d = e.apply(map[string]any{"mode": "independent", "changes": []any{p["objects"], p["refs"], p["HEAD"]}})
	if r.Success || !r.HasError(contract.PathNotAllowed) || len(d.Results) != 3 || d.Results[2].ErrorCode != contract.PathNotAllowed || lookalike(filepath.Join(e.root, "evil")) {
		t.Fatalf("independent: only the last change must fail: %+v %+v", r.Errors, d.Results)
	}
}

func TestPreviewShowsThePlantedGitDirectoryAsAConflict(t *testing.T) {
	e := newEnv(t)
	e.put("evil/objects/k", "x")
	e.put("evil/refs/k", "x")
	r := e.c.Call("filesystem_preview_changes", changes(pieces()["HEAD"]))
	if !strings.Contains(string(r.Data), string(contract.PathNotAllowed)) || e.exists("evil/HEAD") {
		t.Fatalf("the preview must show PATH_NOT_ALLOWED: %s", r.Data)
	}
}

func TestMovingOrCopyingTheLastPieceIntoAFakeGitDirectoryIsRefused(t *testing.T) {
	cases := map[string]map[string]any{
		"move file": ch("op", "move", "path", "stash/HEAD", "to", "evil/HEAD"),
		"copy file": ch("op", "copy", "path", "stash/HEAD", "to", "evil/HEAD"),
		"move dir":  ch("op", "move", "path", "stash/refs", "to", "evil/refs"),
		"copy dir":  ch("op", "copy", "path", "stash/refs", "to", "evil/refs", "recursive", true),
		"merge dir": ch("op", "copy", "path", "stash/merge", "to", "evil", "recursive", true, "overwrite", true),
	}
	for name, c := range cases {
		e := newEnv(t, withConfig(allowDestructive)) // a merge into a folder needs it
		e.put("evil/objects/k", "x")
		if name != "move dir" && name != "copy dir" {
			e.put("evil/refs/k", "x")
		}
		if name == "move dir" || name == "copy dir" {
			e.put("evil/HEAD", "ref: x\n")
		}
		e.put("stash/HEAD", "ref: refs/heads/main\n")
		e.put("stash/refs/k", "x")
		e.put("stash/merge/HEAD", "ref: refs/heads/main\n")
		r, _ := e.apply(changes(c))
		if r.Success || !r.HasError(contract.PathNotAllowed) || lookalike(filepath.Join(e.root, "evil")) {
			t.Errorf("%s: want PATH_NOT_ALLOWED and no lookalike: %+v", name, r.Errors)
		}
	}
}

func TestRestoreThatWouldRebuildAGitDirectoryIsRefused(t *testing.T) {
	for _, only := range []bool{false, true} {
		e := newEnv(t)
		e.put("evil/HEAD", "ref: refs/heads/main\n")
		e.put("evil/objects/k", "x")
		e.put("evil/refs/k", "x")
		id := decode[struct {
			ID string `json:"backup_id"`
		}](t, e.c.Call("filesystem_create_backup", map[string]any{"paths": []any{"evil"}})).ID
		if err := os.RemoveAll(filepath.Join(e.root, "evil", "refs")); err != nil {
			t.Fatal(err)
		}
		args, name := map[string]any{"backup_id": id}, "whole backup"
		if only {
			args, name = map[string]any{"backup_id": id, "paths": []any{"evil/refs"}}, "only refs"
		}
		r := e.c.Call("filesystem_restore_backup", args)
		if r.Success || !r.HasError(contract.PathNotAllowed) || lookalike(filepath.Join(e.root, "evil")) {
			t.Errorf("%s: want PATH_NOT_ALLOWED and no lookalike: %+v", name, r.Errors)
		}
	}
}

func TestWritingTheHarmlessPiecesOfAGitDirectoryStillWorks(t *testing.T) {
	e := newEnv(t)
	r, _ := e.apply(changes(ch("op", "write", "path", "docs/HEAD", "content", "h"), ch("op", "write", "path", "docs/objects/a", "content", "o")))
	if !r.Success {
		t.Fatalf("two of the three pieces are an ordinary folder: %+v", r.Errors)
	}
}

// --- memory of edit replace_all ---

func allocated(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

func TestReplaceAllThatWouldPassTheFileLimitIsRefusedBeforeItAllocatesTheResult(t *testing.T) {
	e := newEnv(t)
	e.put("big.txt", strings.Repeat("a", 64<<10))
	probe := changes(ch("op", "edit", "path", "big.txt", "edits", edits("a", strings.Repeat("b", 4<<10), true)))
	var r struct{ conflicts string }
	bytes := allocated(func() {
		p := e.c.Call("filesystem_preview_changes", probe)
		r.conflicts = string(p.Data)
	})
	if !strings.Contains(r.conflicts, string(contract.LimitExceeded)) {
		t.Fatalf("the preview must show LIMIT_EXCEEDED: %s", r.conflicts)
	}
	if bytes > 64<<20 {
		t.Fatalf("the refusal allocated %d MiB; it must check the size before it builds the result", bytes>>20)
	}
	r2, _ := e.apply(probe)
	if r2.Success || !r2.HasError(contract.LimitExceeded) || e.get("big.txt") != strings.Repeat("a", 64<<10) {
		t.Fatalf("apply: want LIMIT_EXCEEDED and an unchanged file: %+v", r2.Errors)
	}
}

func TestReplaceAllThatFitsTheLimitStillWorks(t *testing.T) {
	e := newEnv(t)
	e.put("a.txt", strings.Repeat("a", 100))
	r, _ := e.apply(changes(ch("op", "edit", "path", "a.txt", "edits", edits("a", "bb", true))))
	if !r.Success || e.get("a.txt") != strings.Repeat("b", 200) {
		t.Fatalf("%+v", r.Errors)
	}
}

func TestSeveralGrowingEditsAreCheckedAfterEachStep(t *testing.T) {
	e := newEnv(t, withOptions(fsops.Options{MaxFileBytes: 1000}))
	e.put("a.txt", strings.Repeat("a", 400))
	step := edits("a", "bb", true)
	r, _ := e.apply(changes(ch("op", "edit", "path", "a.txt", "edits", append(step, edits("b", "cc", true)...))))
	if r.Success || !r.HasError(contract.LimitExceeded) || e.get("a.txt") != strings.Repeat("a", 400) {
		t.Fatalf("want LIMIT_EXCEEDED and an unchanged file: %+v", r.Errors)
	}
}

func TestNewTextOverTheFileLimitIsRefused(t *testing.T) {
	e := newEnv(t, withOptions(fsops.Options{MaxFileBytes: 1000}))
	e.put("a.txt", "x")
	r, _ := e.apply(changes(ch("op", "edit", "path", "a.txt", "edits", edits("x", strings.Repeat("y", 2000)))))
	if r.Success || !r.HasError(contract.LimitExceeded) || e.get("a.txt") != "x" {
		t.Fatalf("want LIMIT_EXCEEDED: %+v", r.Errors)
	}
	p := e.c.Call("filesystem_preview_changes", changes(ch("op", "edit", "path", "a.txt", "edits", edits("x", strings.Repeat("y", 2000)))))
	if !strings.Contains(string(p.Data), string(contract.LimitExceeded)) && !p.HasError(contract.LimitExceeded) {
		t.Fatalf("the preview must refuse it too: %s %+v", p.Data, p.Errors)
	}
}

// --- restore must not delete what a direct delete would refuse ---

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
	e := newEnv(t, withConfig(allowDestructive))
	id := moveIntoBackedUpAbsentPath(t, e)
	r := e.c.Call("filesystem_restore_backup", map[string]any{"backup_id": id})
	if !r.Success || e.exists("trash") {
		t.Fatalf("with the flag the restore removes trash: %+v", r.Errors)
	}
}

func TestRestoreThatTrimsATreeFromARestoredDirectoryNeedsTheFlagToo(t *testing.T) {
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

func TestAFailedBatchRollsBackADirectoryItCreatedWithoutTheFlag(t *testing.T) {
	e := newEnv(t)
	r, d := e.apply(changes(ch("op", "write", "path", "new/dir/f.txt", "content", "x"), ch("op", "edit", "path", "missing.txt", "edits", edits("a", "b"))))
	if r.Success || !d.RolledBack || e.exists("new") {
		t.Fatalf("the server's own rollback must work without the flag: %+v", r.Errors)
	}
}

// --- hashing has a time and a size limit ---

func TestDiffOfDirectoriesStopsAtTheHashingLimit(t *testing.T) {
	e := newEnv(t, withOptions(fsops.Options{MaxFileBytes: 1000})) // the hashing limit is 64 times this
	for _, n := range []string{"a", "b", "c"} {
		e.put("l/"+n, strings.Repeat("1", 30000))
		e.put("r/"+n, strings.Repeat("2", 30000))
	}
	r := e.c.Call("filesystem_diff", map[string]any{"left": "l", "right": "r"})
	if r.Success || !r.HasError(contract.LimitExceeded) {
		t.Fatalf("want LIMIT_EXCEEDED: %+v %s", r.Errors, r.Data)
	}
}

func TestDiffOfDirectoriesWithinTheHashingLimitStillWorks(t *testing.T) {
	e := newEnv(t, withOptions(fsops.Options{MaxFileBytes: 1000}))
	e.put("l/a", strings.Repeat("1", 20000))
	e.put("r/a", strings.Repeat("2", 20000))
	e.put("l/same", "s")
	e.put("r/same", "s")
	r := e.c.Call("filesystem_diff", map[string]any{"left": "l", "right": "r", "detail": "files"})
	var d struct {
		Changed []string `json:"changed"`
	}
	r.DataInto(t, &d)
	if !r.Success || len(d.Changed) != 1 || d.Changed[0] != "a" {
		t.Fatalf("%+v %s", r.Errors, r.Data)
	}
}

func TestMetadataSha256StopsAtTheHashingLimitAndKeepsEarlierItems(t *testing.T) {
	e := newEnv(t, withOptions(fsops.Options{MaxFileBytes: 1000}))
	paths := []any{}
	for _, n := range []string{"a", "b", "c"} {
		e.put(n, strings.Repeat(n, 30000))
		paths = append(paths, n)
	}
	r := e.c.Call("filesystem_get_metadata", map[string]any{"paths": paths, "include_sha256": true})
	var d struct {
		Items []struct {
			Path   string              `json:"path"`
			SHA256 string              `json:"sha256"`
			Error  *contract.ItemError `json:"error"`
		} `json:"items"`
	}
	r.DataInto(t, &d)
	if r.Success || len(d.Items) != 3 || d.Items[0].SHA256 != sum(strings.Repeat("a", 30000)) || d.Items[1].SHA256 != sum(strings.Repeat("b", 30000)) {
		t.Fatalf("the first two items fit the limit: %+v", d.Items)
	}
	if d.Items[2].Error == nil || d.Items[2].Error.Code != contract.LimitExceeded || !r.HasError(contract.LimitExceeded) {
		t.Fatalf("the third item must fail with LIMIT_EXCEEDED: %+v", d.Items[2])
	}
}

// --- a stopped search or list is not an empty answer ---

func timedOutEnv(t *testing.T) *env {
	e := newEnv(t, withConfig(func(c *contract.Config) { c.Timeout = time.Nanosecond }))
	e.put("a.txt", "needle")
	e.put("sub/b.txt", "needle")
	return e
}

func TestSearchThatStoppedOnTheTimeLimitSaysSoInsteadOfFindingNothing(t *testing.T) {
	e := timedOutEnv(t)
	r := e.c.Call("filesystem_search", map[string]any{"mode": "text", "query": "needle"})
	if r.Success || !r.HasError(contract.OperationTimeout) {
		t.Fatalf("want OPERATION_TIMEOUT, got success=%v summary=%q", r.Success, r.Summary)
	}
	if !decode[searchData](t, r).Truncated {
		t.Fatalf("the data must say it stopped: %s", r.Data)
	}
}

func TestListThatStoppedOnTheTimeLimitSaysSoInsteadOfListingNothing(t *testing.T) {
	e := timedOutEnv(t)
	r := e.c.Call("filesystem_list_directory", map[string]any{"depth": 2})
	if r.Success || !r.HasError(contract.OperationTimeout) {
		t.Fatalf("want OPERATION_TIMEOUT, got success=%v summary=%q", r.Success, r.Summary)
	}
	if !decode[listData](t, r).Truncated {
		t.Fatalf("the data must say it stopped: %s", r.Data)
	}
}

func TestAppliedBatchWithAHugeResponseStaysASuccessAndKeepsTheBackupID(t *testing.T) {
	e := newEnv(t, withConfig(func(c *contract.Config) { c.MaxResponseBytes = 4096 }))
	var list []map[string]any
	for i := 0; i < 60; i++ {
		list = append(list, ch("op", "write", "path", "dir/file-with-a-long-name-"+strings.Repeat("x", 30)+string(rune('a'+i%26))+string(rune('a'+i/26)), "content", "c"))
	}
	r, d := e.apply(changes(list...))
	if !r.Success || r.IsError || len(r.Errors) != 0 || !strings.HasPrefix(r.OperationID, "op_") {
		t.Fatalf("the writes happened, so the call is a success: %+v", r.Errors)
	}
	if d.BackupID == "" || len(r.Warnings) != 1 || !strings.Contains(r.Warnings[0], "RESPONSE_TOO_LARGE") {
		t.Fatalf("want the backup id and one RESPONSE_TOO_LARGE warning: %s %v", r.Data, r.Warnings)
	}
	if !e.exists("dir/file-with-a-long-name-" + strings.Repeat("x", 30) + "aa") {
		t.Fatal("the files must be written")
	}
}

func TestUndoOfAnApplyNeedsNoFlagUntilSomeoneChangesWhatItCreated(t *testing.T) {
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

func TestAGitDirectoryPlantedUnderAnotherCaseIsRefusedToo(t *testing.T) {
	e := newEnv(t)
	e.put("evil/Objects/k", "x")
	e.put("evil/REFS/k", "x")
	r, _ := e.apply(changes(ch("op", "write", "path", "evil/head", "content", "ref: refs/heads/main\n")))
	if r.Success || !r.HasError(contract.PathNotAllowed) || e.exists("evil/head") {
		t.Fatalf("a case-insensitive disk finds HEAD under head: %+v", r.Errors)
	}
}
