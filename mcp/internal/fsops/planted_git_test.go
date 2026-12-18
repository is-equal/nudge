package fsops_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/is-equal/nudge/mcp/internal/contract"
)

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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
	e := newEnv(t)
	e.put("evil/objects/k", "x")
	e.put("evil/refs/k", "x")
	r := e.c.Call("filesystem_preview_changes", changes(pieces()["HEAD"]))
	if !strings.Contains(string(r.Data), string(contract.PathNotAllowed)) || e.exists("evil/HEAD") {
		t.Fatalf("the preview must show PATH_NOT_ALLOWED: %s", r.Data)
	}
}

func TestMovingOrCopyingTheLastPieceIntoAFakeGitDirectoryIsRefused(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
	e := newEnv(t)
	r, _ := e.apply(changes(ch("op", "write", "path", "docs/HEAD", "content", "h"), ch("op", "write", "path", "docs/objects/a", "content", "o")))
	if !r.Success {
		t.Fatalf("two of the three pieces are an ordinary folder: %+v", r.Errors)
	}
}

func TestAGitDirectoryPlantedUnderAnotherCaseIsRefusedToo(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("evil/Objects/k", "x")
	e.put("evil/REFS/k", "x")
	r, _ := e.apply(changes(ch("op", "write", "path", "evil/head", "content", "ref: refs/heads/main\n")))
	if r.Success || !r.HasError(contract.PathNotAllowed) || e.exists("evil/head") {
		t.Fatalf("a case-insensitive disk finds HEAD under head: %+v", r.Errors)
	}
}
