package fsops_test

import (
	"strings"
	"testing"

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
	e := gitEnv(t)
	before := snapshot(t, e.root)
	r, _ := e.apply(changes(ch("op", "write", "path", "new.txt", "content", "x"), ch("op", "write", "path", ".git/config", "content", "y")))
	if r.Success || !r.HasError(contract.PathNotAllowed) || e.exists("new.txt") || snapshot(t, e.root) != before {
		t.Fatalf("nothing may change: %+v", r.Errors)
	}
}

func TestRestoreIntoDotGitIsRefusedEvenForABackupOfTheDirectoryAbove(t *testing.T) {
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
