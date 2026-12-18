package fsops

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"time"

	"github.com/is-equal/nudge/mcp/internal/contract"
)

type createBackupIn struct {
	Paths []string `json:"paths" jsonschema:"files or directories to back up"`
	Label string   `json:"label,omitempty" jsonschema:"short note that says why the backup was made"`
}

type restoreIn struct {
	BackupID string   `json:"backup_id" jsonschema:"id from filesystem_create_backup, filesystem_apply_changes or filesystem_list_backups"`
	Paths    []string `json:"paths,omitempty" jsonschema:"restore only these paths of the backup; default is everything in it"`
}

type listBackupsIn struct {
	Limit int `json:"limit,omitempty" jsonschema:"most backups to return; default 20"`
}

type backupInfo struct {
	BackupID    string `json:"backup_id"`
	Created     string `json:"created"`
	Label       string `json:"label,omitempty"`
	Files       int    `json:"files"`
	Bytes       int64  `json:"bytes"`
	OperationID string `json:"operation_id,omitempty"`
}

func (f *server) addBackupTools() {
	contract.Add(f.s, contract.Tool{
		Name:  "filesystem_create_backup",
		Title: "Create a backup",
		Description: "Save a copy of files or directories before a risky change. Use it when you plan edits outside filesystem_apply_changes, which makes its own backup. " +
			"Directories are saved with their content. A path that does not exist is recorded as absent, so a restore removes it.\n\n" +
			"Limits: 1000 files and 50 MiB in one backup. It returns the backup_id for filesystem_restore_backup. The server keeps the newest backups, and any younger than 7 days by default.",
		Effect: contract.Additive,
	}, contract.Schema[createBackupIn](
		contract.At("paths", contract.MinItems(1)),
		contract.At("label", contract.Length(0, 200)),
	), f.createBackup)

	contract.Add(f.s, contract.Tool{
		Name:  "filesystem_restore_backup",
		Title: "Restore a backup",
		Description: "Put files back as a backup saved them. Use it to undo filesystem_apply_changes or to return to a state that filesystem_create_backup saved. " +
			"Files that did not exist at backup time are deleted, and a restored directory loses files that the backup does not list. " +
			"A restore that would delete a directory that has content and that the backup did not hold is refused, like a recursive delete, unless the person started the server with that permission.\n\n" +
			"Before it changes anything it saves the current state in a new backup and returns its id as undo_backup_id, so a restore can itself be undone. " +
			"Pass paths to restore only part of the backup.",
		Effect: contract.Destructive,
	}, contract.Schema[restoreIn](
		contract.At("backup_id", contract.Pattern(`^bk_[A-Za-z0-9_]+$`)),
		contract.At("paths", contract.MinItems(1)),
	), f.restoreBackup)

	contract.Add(f.s, contract.Tool{
		Name:  "filesystem_list_backups",
		Title: "List backups",
		Description: "List the saved backups of this project, newest first, with their id, time, label, number of files and size. " +
			"Use it to find the backup_id for filesystem_restore_backup.",
		Effect:     contract.ReadOnly,
		Idempotent: true,
	}, contract.Schema[listBackupsIn](contract.At("limit", contract.Range(1, 200))), f.listBackups)
}

func (f *server) createBackup(ctx context.Context, c *contract.Call, in createBackupIn) contract.Result {
	if e := f.batchLimit(len(in.Paths), "paths"); e != nil {
		return contract.Fail("Too many paths", e)
	}
	var targets []loc
	for _, p := range in.Paths {
		l, e := f.locateReadable(p)
		if e != nil {
			return contract.Fail("Invalid path", e)
		}
		targets = append(targets, l)
	}
	release, e := f.lockWrite(ctx, targets)
	if e != nil {
		return contract.Fail("Backup failed: the project is busy", e)
	}
	defer release()
	m, e := f.snapshot(targets, in.Label, c.OperationID)
	if e != nil {
		return contract.Fail("Backup failed", e)
	}
	res := contract.OK(fmt.Sprintf("Backed up %d files", m.Files), map[string]any{"backup_id": m.ID, "files": m.Files, "bytes": m.Bytes})
	res.Resources = displayAll(f, targets)
	return res
}

func displayAll(f *server, locs []loc) []string {
	out := make([]string, len(locs))
	for i, l := range locs {
		out[i] = f.display(l)
	}
	return out
}

func (f *server) restoreBackup(ctx context.Context, c *contract.Call, in restoreIn) contract.Result {
	if e := f.batchLimit(len(in.Paths), "paths"); e != nil {
		return contract.Fail("Too many paths", e)
	}
	var only []loc
	for _, p := range in.Paths {
		l, e := f.locate(p)
		if e != nil {
			return contract.Fail("Invalid path", e)
		}
		only = append(only, l)
	}
	release, e := f.lockWrite(ctx, f.restoreLocs(in.BackupID, only))
	if e != nil {
		return contract.Fail("Restore failed: the project is busy", e)
	}
	defer release()
	root, err := f.backups.open(true)
	if err != nil {
		return contract.Fail("Restore failed", contract.Errorf(contract.InternalError, "the backup directory cannot be opened: %v", err))
	}
	m, e := f.loadManifest(root, in.BackupID)
	if e != nil {
		return contract.Fail("Restore failed", e)
	}
	items, e := f.validate(root, m, only, true)
	if e != nil {
		return contract.Fail("Restore refused", e)
	}
	if len(items) == 0 {
		return contract.Fail("Nothing to restore", contract.Errorf(contract.ResourceNotFound, "the backup holds none of the given paths"))
	}
	if at := f.restoreDeletesTree(items, len(only) == 0); at != nil {
		if e := f.s.RequireDestructive("a restore that deletes a directory with its content"); e != nil {
			return contract.Fail("Restore refused", e.On(f.display(*at)))
		}
	}
	undo, e := f.snapshot(restoreTargets(items), "before restoring "+m.ID, c.OperationID)
	if e != nil {
		return contract.Fail("Restore failed before any change", e)
	}
	restored, deleted, errs := f.restoreEntries(items)
	touched := displayAll(f, restoreTargets(items))
	if len(errs) > 0 {
		res := contract.Result{Summary: fmt.Sprintf("Restore failed for %d paths", len(errs)), Errors: errs}
		res.Data = map[string]any{"backup_id": m.ID, "undo_backup_id": undo.ID, "restored": restored}
		res.Warnings = []string{"the restore did not finish, and nothing was deleted; filesystem_restore_backup with undo_backup_id returns to the state before it"}
		res.Resources = touched
		return res
	}
	res := contract.OK(fmt.Sprintf("Restored %d paths and removed %d", restored, deleted),
		map[string]any{"backup_id": m.ID, "undo_backup_id": undo.ID, "restored": restored, "deleted": deleted})
	res.Essentials = map[string]any{"backup_id": m.ID, "undo_backup_id": undo.ID}
	res.Resources = touched
	return res
}

func restoreTargets(items []restorable) []loc {
	locs := make([]loc, len(items))
	for i, it := range items {
		locs[i] = it.at
	}
	return locs
}

func (f *server) listBackups(ctx context.Context, c *contract.Call, in listBackupsIn) contract.Result {
	out := []backupInfo{}
	root, err := f.backups.open(false)
	if err != nil {
		return contract.OK("No backups", map[string]any{"backups": out})
	}
	ids := f.backupIDs(root)
	sort.Sort(sort.Reverse(sort.StringSlice(ids)))
	for _, id := range ids {
		if len(out) == or(in.Limit, 20) {
			break
		}
		m, e := f.loadManifest(root, id)
		if e != nil {
			continue
		}
		out = append(out, backupInfo{BackupID: m.ID, Created: m.Created.Format(time.RFC3339), Label: m.Label, Files: m.Files, Bytes: m.Bytes, OperationID: m.OperationID})
	}
	return contract.OK(fmt.Sprintf("Found %d backups", len(out)), map[string]any{"backups": out})
}

// restoreLocs are the paths that a restore may change: the given ones, or every entry of the
// backup. The manifest is read before the lock only to find them; it is read again under it.
func (f *server) restoreLocs(id string, only []loc) []loc {
	if len(only) > 0 {
		return only
	}
	root, err := f.backups.open(false)
	if err != nil {
		return nil
	}
	m, e := f.loadManifest(root, id)
	if e != nil {
		return nil
	}
	var locs []loc
	for _, en := range m.Entries {
		if l, e := f.locate(filepath.Join(en.Root, en.Rel)); e == nil {
			locs = append(locs, l)
		}
	}
	return locs
}
