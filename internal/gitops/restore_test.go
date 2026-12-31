package gitops_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/is-equal/nudge/internal/contract"
	"github.com/is-equal/nudge/internal/gitops"
	"github.com/is-equal/nudge/internal/mcptest"
)

// restoreServer is a server with a state directory of its own, so a test can count its backups.
func restoreServer(t *testing.T, dir string, opts gitops.Options) (*mcptest.Client, string) {
	t.Helper()
	cfg := mcptest.Config("git-mcp", dir)
	cfg.StateDir = realPath(t, t.TempDir())
	return connectWith(t, cfg, opts), cfg.StateDir
}

func backupIDs(t *testing.T, state string) []string {
	t.Helper()
	found, err := filepath.Glob(filepath.Join(state, "backups", "*", "bk_*"))
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]string, len(found))
	for i, f := range found {
		ids[i] = filepath.Base(f)
	}
	return ids
}

// discard changes a.txt and restores it, and returns the id of the backup.
func discard(t *testing.T, c *mcptest.Client, dir, content string) string {
	t.Helper()
	write(t, dir, "a.txt", content)
	var d struct{ Backup struct{ ID string } }
	ok(t, c, "git_restore_files", args{"paths": []string{"a.txt"}}).DataInto(t, &d)
	if d.Backup.ID == "" {
		t.Fatal("the call must return the id of its backup")
	}
	return d.Backup.ID
}

func TestRestoreBackupsAreRemovedByCountSizeAndAge(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)

	c, state := restoreServer(t, dir, gitops.Options{BackupKeep: 2})
	first := discard(t, c, dir, "1\n")
	discard(t, c, dir, "2\n")
	last := discard(t, c, dir, "3\n")
	if ids := backupIDs(t, state); len(ids) != 2 {
		t.Fatalf("only the 2 newest backups stay, got %v", ids)
	}
	wantCode(t, c.Call("git_restore_files", args{"backup": first}), contract.ResourceNotFound)
	ok(t, c, "git_restore_files", args{"backup": last})

	// Two backups of 20 bytes do not fit in 30, so the older one goes.
	c, state = restoreServer(t, dir, gitops.Options{BackupMaxBytes: 30})
	discard(t, c, dir, "0123456789012345678\n")
	kept := discard(t, c, dir, "abcdefghijklmnopqrs\n")
	if ids := backupIDs(t, state); len(ids) != 1 || ids[0] != kept {
		t.Fatalf("the oldest backup goes when the total is over the cap: %v, kept %s", ids, kept)
	}
	// A call whose files are over the cap has no backup, so it changes nothing.
	big := "0123456789012345678901234567890123456789\n"
	write(t, dir, "a.txt", big)
	wantCode(t, c.Call("git_restore_files", args{"paths": []string{"a.txt"}}), contract.LimitExceeded)
	if got, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(got) != big {
		t.Fatalf("a call without a backup must change nothing, got %q", got)
	}

	// A server that starts removes the backups that are past their age, of every repository.
	old := filepath.Join(state, "backups", "another-repository", "bk_20200101T000000000000Z_00000000")
	if err := os.MkdirAll(old, 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := mcptest.Config("git-mcp", dir)
	cfg.StateDir = state
	connectWith(t, cfg, gitops.Options{})
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("a backup from 2020 must be gone after a start: %v", err)
	}
	if ids := backupIDs(t, state); len(ids) != 1 || ids[0] != kept {
		t.Fatalf("a start must keep a backup that is not old: %v", ids)
	}
}

func TestRestoreRefusesASecretFileAndKeepsNoCopyOfIt(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	commitFile(t, dir, "nudge.yaml", "secret_files:\n  - config/creds.txt\n", "chore: protect creds")
	commitFile(t, dir, "config/creds.txt", "token=old\n", "chore: add creds")
	write(t, dir, "config/creds.txt", "token=new\n")
	c, state := restoreServer(t, dir, gitops.Options{})
	r := c.Call("git_restore_files", args{"paths": []string{"config/creds.txt"}})
	var d struct{ Results []struct{ Status string } }
	r.DataInto(t, &d)
	wantCode(t, r, contract.PathNotAllowed)
	if len(d.Results) != 1 || d.Results[0].Status != "secret" {
		t.Fatalf("want the status secret: %s", r.Data)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "config", "creds.txt")); string(got) != "token=new\n" {
		t.Fatalf("a secret file must stay as it was, got %q", got)
	}
	if ids := backupIDs(t, state); len(ids) != 0 {
		t.Fatalf("a refused call must leave no backup: %v", ids)
	}
}

func TestRestoreAndItsUndoKeepASymbolicLinkALink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a symbolic link needs a permission on Windows")
	}
	t.Parallel()
	dir := seededRepo(t)
	link := filepath.Join(dir, "link")
	if err := os.Symlink("a.txt", link); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "add", "--", "link")
	git(t, dir, "commit", "-q", "-m", "feat: add a link")
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("elsewhere.txt", link); err != nil {
		t.Fatal(err)
	}
	c, _ := restoreServer(t, dir, gitops.Options{})
	var d struct{ Backup struct{ ID string } }
	ok(t, c, "git_restore_files", args{"paths": []string{"link"}}).DataInto(t, &d)
	if target, err := os.Readlink(link); err != nil || target != "a.txt" {
		t.Fatalf("the link must point to a.txt again: %q %v", target, err)
	}
	ok(t, c, "git_restore_files", args{"backup": d.Backup.ID})
	if target, err := os.Readlink(link); err != nil || target != "elsewhere.txt" {
		t.Fatalf("the undo must bring the changed link back, as a link: %q %v", target, err)
	}
}
