package fsops_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/is-equal/nudge/mcp/internal/contract"
)

const gitMessage = "changes inside .git are not allowed"

func gitEnv(t *testing.T) *env {
	e := newEnv(t, withConfig(allowDestructive))
	e.put(".git/config", "[core]\n")
	e.put(".git/hooks/pre-commit", "#!/bin/sh\n")
	e.put("src/a.txt", "A")
	e.put("repo/.git/config", "[core]\n")
	e.put("repo/file.txt", "F")
	return e
}

func TestEveryChangeInsideDotGitIsRefusedAndNothingChanges(t *testing.T) {
	t.Parallel()
	cases := map[string]map[string]any{
		"write":          ch("op", "write", "path", ".git/config", "content", "[core]\nfsmonitor = evil\n"),
		"write new hook": ch("op", "write", "path", ".git/hooks/post-checkout", "content", "x"),
		"write upper":    ch("op", "write", "path", ".GIT/hooks/post-merge", "content", "x"),
		"edit":           ch("op", "edit", "path", ".git/config", "edits", edits("core", "evil")),
		"patch":          ch("op", "patch", "path", ".git/config", "patch", "@@ -1,1 +1,1 @@\n-[core]\n+[evil]\n"),
		"mkdir":          ch("op", "mkdir", "path", ".git/new"),
		"move source":    ch("op", "move", "path", ".git/config", "to", "stolen"),
		"move target":    ch("op", "move", "path", "src/a.txt", "to", ".git/hooks/a"),
		"copy source":    ch("op", "copy", "path", ".git/hooks", "to", "hooks2", "recursive", true),
		"copy target":    ch("op", "copy", "path", "src/a.txt", "to", "repo/.git/hooks/a"),
		"delete":         ch("op", "delete", "path", ".git/hooks/pre-commit"),
		"gitdir pointer": ch("op", "write", "path", "src/.git", "content", "gitdir: ../.git\n"),
		"whole repo":     ch("op", "move", "path", "repo", "to", "repo2"),
		"copy repo":      ch("op", "copy", "path", "repo", "to", "repo3", "recursive", true),
		"delete repo":    ch("op", "delete", "path", "repo", "recursive", true),
	}
	for name, c := range cases {
		e := gitEnv(t)
		before := snapshot(t, e.root)
		p := e.c.Call("filesystem_preview_changes", changes(c))
		if !strings.Contains(string(p.Data), string(contract.PathNotAllowed)) {
			t.Errorf("%s: the preview must show a conflict: %s", name, p.Data)
		}
		r, _ := e.apply(changes(c))
		if r.Success || !r.HasError(contract.PathNotAllowed) || !strings.Contains(r.Errors[0].Message, gitMessage) {
			t.Errorf("%s: want PATH_NOT_ALLOWED: %+v", name, r.Errors)
		}
		if snapshot(t, e.root) != before {
			t.Errorf("%s: the disk changed", name)
		}
	}
}

func TestAGitChangeInABatchStopsTheWholeBatchBeforeAnyWrite(t *testing.T) {
	t.Parallel()
	e := gitEnv(t)
	before := snapshot(t, e.root)
	r, _ := e.apply(changes(ch("op", "write", "path", "new.txt", "content", "x"), ch("op", "write", "path", ".git/config", "content", "y")))
	if r.Success || !r.HasError(contract.PathNotAllowed) || e.exists("new.txt") || snapshot(t, e.root) != before {
		t.Fatalf("nothing may change: %+v", r.Errors)
	}
}

func TestRestoreIntoDotGitIsRefusedEvenForABackupOfTheDirectoryAbove(t *testing.T) {
	t.Parallel()
	e := gitEnv(t)
	cb := e.c.Call("filesystem_create_backup", map[string]any{"paths": []any{"."}})
	id := decode[struct {
		ID string `json:"backup_id"`
	}](t, cb).ID
	if !cb.Success {
		t.Fatalf("backup of the directory above .git must work: %+v", cb.Errors)
	}
	e.put(".git/config", "changed outside\n")
	r := e.c.Call("filesystem_restore_backup", map[string]any{"backup_id": id})
	if r.Success || !r.HasError(contract.PathNotAllowed) || e.get(".git/config") != "changed outside\n" {
		t.Fatalf("restore into .git must be refused: %+v", r.Errors)
	}
}

func TestFolderWithHeadAndACommondirFileIsRefusedInAnyOrderAndAcrossCalls(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
	e := newEnv(t)
	e.put("stage/HEAD", "ref: refs/heads/main\n")
	e.put("stage/commondir", "../x\n")
	r, _ := e.apply(changes(ch("op", "move", "path", "stage", "to", "evil")))
	if r.Success || !r.HasError(contract.PathNotAllowed) || e.exists("evil") {
		t.Fatalf("want PATH_NOT_ALLOWED: %+v", r.Errors)
	}
}

func TestFilesNamedHeadAndCommondirInSeparateFoldersAreFine(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	r, _ := e.apply(changes(ch("op", "write", "path", "a/HEAD", "content", "x"), ch("op", "write", "path", "b/commondir", "content", "y")))
	if !r.Success {
		t.Fatalf("got %+v", r.Errors)
	}
}

func bareEnv(t *testing.T) *env {
	e := gitEnv(t)
	e.put("bare.git/HEAD", "ref: refs/heads/main\n")
	e.put("bare.git/objects/info/x", "x")
	e.put("bare.git/refs/heads/main", "abc")
	e.put("bare.git/hooks/pre-receive", "#!/bin/sh\n")
	e.put("box/bare.git/HEAD", "ref: refs/heads/main\n")
	e.put("box/bare.git/objects/x", "x")
	e.put("box/bare.git/refs/x", "x")
	e.link("hooks-link", ".git/hooks")
	e.link("g", ".git")
	e.link("srclink", "src")
	return e
}

func TestNoChangeGoesThroughASymlinkedDirectoryOrReachesGit(t *testing.T) {
	t.Parallel()
	cases := map[string]map[string]any{
		"write through hooks link": ch("op", "write", "path", "hooks-link/pre-commit", "content", "evil"),
		"write through git link":   ch("op", "write", "path", "g/config", "content", "evil"),
		"move into hooks link":     ch("op", "move", "path", "src/a.txt", "to", "hooks-link/pre-commit2"),
		"move out of git link":     ch("op", "move", "path", "g/config", "to", "stolen"),
		"copy into git link":       ch("op", "copy", "path", "src/a.txt", "to", "g/hooks/x"),
		"delete through link":      ch("op", "delete", "path", "hooks-link/pre-commit"),
		"mkdir through link":       ch("op", "mkdir", "path", "g/new"),
		"edit through link":        ch("op", "edit", "path", "g/config", "edits", edits("core", "evil")),
		"write through plain link": ch("op", "write", "path", "srclink/new.txt", "content", "x"),
		"ntfs stream":              ch("op", "write", "path", ".git::$INDEX_ALLOCATION/config", "content", "x"),
		"ntfs trailing dot":        ch("op", "write", "path", ".git./config", "content", "x"),
		"short name":               ch("op", "write", "path", "GIT~1/config", "content", "x"),
		"short name digits":        ch("op", "write", "path", "git~12/config", "content", "x"),
		"bare repo hook":           ch("op", "write", "path", "bare.git/hooks/pre-receive", "content", "evil"),
		"bare repo in a dir":       ch("op", "write", "path", "box/bare.git/hooks/new", "content", "evil"),
		"move a bare repo":         ch("op", "move", "path", "bare.git", "to", "bare2"),
		"move a dir with a bare":   ch("op", "move", "path", "box", "to", "box2"),
		"delete a dir with a bare": ch("op", "delete", "path", "box", "recursive", true),
	}
	for name, c := range cases {
		e := bareEnv(t)
		before := snapshot(t, e.root)
		p := e.c.Call("filesystem_preview_changes", changes(c))
		if !strings.Contains(string(p.Data), string(contract.PathNotAllowed)) {
			t.Errorf("%s: the preview must show a conflict: %s", name, p.Data)
		}
		r, _ := e.apply(changes(c))
		if r.Success || !r.HasError(contract.PathNotAllowed) {
			t.Errorf("%s: want PATH_NOT_ALLOWED: %+v", name, r.Errors)
		}
		if snapshot(t, e.root) != before {
			t.Errorf("%s: the disk changed", name)
		}
	}
}

func TestRestoreRefusesAnEntryThatGoesThroughASymlink(t *testing.T) {
	t.Parallel()
	e := bareEnv(t)
	e.put("note.txt", "N")
	id := decode[struct {
		ID string `json:"backup_id"`
	}](t, e.c.Call("filesystem_create_backup", map[string]any{"paths": []any{"note.txt"}})).ID
	manifest := filepath.Join(e.backupDir(), id, "manifest.json")
	body, _ := os.ReadFile(manifest)
	os.WriteFile(manifest, []byte(strings.Replace(string(body), `"rel": "note.txt"`, `"rel": "hooks-link/pre-commit"`, 1)), 0o600)
	r := e.c.Call("filesystem_restore_backup", map[string]any{"backup_id": id})
	if r.Success || !r.HasError(contract.PathNotAllowed) || e.get(".git/hooks/pre-commit") != "#!/bin/sh\n" {
		t.Fatalf("want PATH_NOT_ALLOWED and no change: %+v", r.Errors)
	}
}

func TestReadsStillFollowLinksInsideTheRootAndSeeGitDirectories(t *testing.T) {
	t.Parallel()
	e := bareEnv(t)
	if d, ok := read(e, ch("path", "hooks-link/pre-commit"), ch("path", "bare.git/HEAD")); !ok || d.Files[0].Content != "#!/bin/sh\n" {
		t.Fatalf("reads must work: %+v", d.Files)
	}
	if r := e.c.Call("filesystem_create_backup", map[string]any{"paths": []any{"bare.git"}}); !r.Success {
		t.Fatalf("backup of a git directory must work: %+v", r.Errors)
	}
}

func TestCopyMergeNeverWritesThroughASymlinkInsideTheTarget(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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

func TestABatchOfWritesIntoExistingDeepFoldersIsCheckedInTimeLinearInTheDepth(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var cs []map[string]any
	var made []string
	for i := 0; i < 60; i++ {
		dir := fmt.Sprintf("top%02d", i) + strings.Repeat("/d", 59)
		e.put(dir+"/old.txt", "o")
		made = append(made, dir+"/new.txt")
		cs = append(cs, ch("op", "write", "path", dir+"/new.txt", "content", "x"))
	}
	start := time.Now()
	r, _ := e.apply(changes(cs...))
	took := time.Since(start)
	if !r.Success || e.get(made[0]) != "x" || e.get(made[59]) != "x" {
		t.Fatalf("the batch must be written: %+v", r.Errors)
	}
	t.Logf("took %s", took)
	// The bound is generous: the point is that the time does not grow with the square of the depth.
	if took > 20*time.Second {
		t.Fatalf("a batch of 60 writes into folders 60 levels deep took %s", took)
	}
}

func TestAWriteBelowASymlinkThatAnEarlierChangeOfTheSameBatchCreatedIsRefused(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("src/f.txt", "F")
	e.put("real/keep.txt", "K")
	e.link("src/lnk", "../real")
	before := snapshot(t, e.root)
	r, d := e.apply(changes(
		ch("op", "copy", "path", "src", "to", "dst", "recursive", true),
		ch("op", "write", "path", "dst/lnk/planted.txt", "content", "x"),
	))
	if r.Success || !r.HasError(contract.PathNotAllowed) || !d.RolledBack || e.exists("real/planted.txt") {
		t.Fatalf("want PATH_NOT_ALLOWED and nothing written through the new link: %+v %+v", r.Errors, d)
	}
	if snapshot(t, e.root) != before {
		t.Fatal("the failed batch must leave no change")
	}
}
