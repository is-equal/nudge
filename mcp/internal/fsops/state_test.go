package fsops_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/is-equal/nudge/mcp/internal/contract"
	"github.com/is-equal/nudge/mcp/internal/fsops"
)

type backupList struct {
	Backups []struct {
		BackupID string `json:"backup_id"`
	} `json:"backups"`
}

func TestAnotherProjectNeverPrunesOrListsMyBackups(t *testing.T) {
	t.Parallel()
	shared := t.TempDir()
	share := withConfig(func(c *contract.Config) { c.StateDir = shared })
	keep50 := withOptions(fsops.Options{BackupMaxAge: time.Nanosecond})
	a, b := newEnv(t, share, keep50), newEnv(t, share, keep50)
	a.put("f.txt", "A\n")
	_, mine := a.apply(changes(ch("op", "write", "path", "f.txt", "content", "A2\n", "expected_sha256", sum("A\n"))))
	for i := 0; i < 55; i++ {
		if r, _ := b.apply(changes(ch("op", "mkdir", "path", "d"+string(rune('a'+i%26))+string(rune('a'+i/26))))); !r.Success {
			t.Fatalf("project B call %d: %+v", i, r.Errors)
		}
	}
	if got := decode[backupList](t, b.c.Call("filesystem_list_backups", map[string]any{"limit": 200})); len(got.Backups) != 50 {
		for _, x := range got.Backups {
			if x.BackupID == mine.BackupID {
				t.Fatalf("project B lists the backup of project A")
			}
		}
		t.Fatalf("project B must keep its own 50 backups, has %d", len(got.Backups))
	}
	if r := b.c.Call("filesystem_restore_backup", map[string]any{"backup_id": mine.BackupID}); r.Success || !r.HasError(contract.ResourceNotFound) {
		t.Fatalf("project B cannot restore the backup of project A: %+v", r.Errors)
	}
	if r := a.c.Call("filesystem_restore_backup", map[string]any{"backup_id": mine.BackupID}); !r.Success || a.get("f.txt") != "A\n" {
		t.Fatalf("project A must still restore its backup: %+v", r.Errors)
	}
}

func TestABurstOfCallsKeepsABackupYoungerThanTheMaxAge(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withOptions(fsops.Options{BackupKeep: 3}))
	_, first := e.apply(changes(ch("op", "mkdir", "path", "first")))
	for i := 0; i < 10; i++ {
		e.apply(changes(ch("op", "mkdir", "path", "d"+string(rune('a'+i)))))
	}
	if r := e.c.Call("filesystem_restore_backup", map[string]any{"backup_id": first.BackupID}); !r.Success {
		t.Fatalf("a backup younger than 7 days must survive a burst: %+v", r.Errors)
	}
}

func TestABackupBeyondTheKeepCountAndOlderThanTheMaxAgeIsPruned(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withOptions(fsops.Options{BackupKeep: 2, BackupMaxAge: time.Nanosecond}))
	_, first := e.apply(changes(ch("op", "mkdir", "path", "first")))
	for i := 0; i < 4; i++ {
		e.apply(changes(ch("op", "mkdir", "path", "d"+string(rune('a'+i)))))
	}
	if got := decode[backupList](t, e.c.Call("filesystem_list_backups", map[string]any{})); len(got.Backups) != 2 {
		t.Fatalf("want the 2 newest backups, got %d", len(got.Backups))
	}
	if r := e.c.Call("filesystem_restore_backup", map[string]any{"backup_id": first.BackupID}); r.Success || !r.HasError(contract.ResourceNotFound) {
		t.Fatalf("the oldest backup must be gone: %+v", r.Errors)
	}
}

func TestStateTokenCoversTheContentOfADirectoryTheChangeActsOn(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("dir/a.txt", "A")
	args := changes(ch("op", "move", "path", "dir", "to", "dir2"))
	p := e.c.Call("filesystem_preview_changes", args)
	args["state_token"] = decode[struct {
		T string `json:"state_token"`
	}](t, p).T
	e.put("dir/a.txt", "changed inside the directory")
	r, _ := e.apply(args)
	if r.Success || !r.HasError(contract.ConcurrentModification) || !e.exists("dir") {
		t.Fatalf("want CONCURRENT_MODIFICATION: %+v", r.Errors)
	}
}

func TestStateTokenOfAHugeDirectoryIsRefusedInsteadOfGuessed(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for i := 0; i < 1010; i++ {
		e.put(fmt.Sprintf("dir/f%04d.txt", i), "x")
	}
	args := changes(ch("op", "move", "path", "dir", "to", "dir2"))
	p := e.c.Call("filesystem_preview_changes", args)
	args["state_token"] = decode[struct {
		T string `json:"state_token"`
	}](t, p).T
	r, _ := e.apply(args)
	if r.Success || !r.HasError(contract.LimitExceeded) || !strings.Contains(r.Errors[0].Message, "state_token") || !e.exists("dir") {
		t.Fatalf("want LIMIT_EXCEEDED about state_token: %+v", r.Errors)
	}
}
