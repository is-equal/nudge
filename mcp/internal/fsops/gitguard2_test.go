package fsops_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/is-equal/nudge/mcp/internal/contract"
)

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
	e := bareEnv(t)
	if d, ok := read(e, ch("path", "hooks-link/pre-commit"), ch("path", "bare.git/HEAD")); !ok || d.Files[0].Content != "#!/bin/sh\n" {
		t.Fatalf("reads must work: %+v", d.Files)
	}
	if r := e.c.Call("filesystem_create_backup", map[string]any{"paths": []any{"bare.git"}}); !r.Success {
		t.Fatalf("backup of a git directory must work: %+v", r.Errors)
	}
}
