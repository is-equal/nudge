package fsops

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// A call whose response was lost is often sent again. A write whose content is already in the
// file reports "unchanged", because the end state is what was asked. An edit, an append or a patch reports
// "unchanged" only when the server itself applied that same change before and the file is still
// exactly what that change produced. A guess from the text could hide the change of another
// writer, so the server keeps a small record of each one that it applied.

const (
	alreadyNote       = "the file already has the content this change would produce, so nothing was changed; the change was probably applied before"
	appendedNote      = "this same text was appended before and the file has not changed since, so nothing was changed; to add it once more on purpose, pass the current sha256 of the file as expected_sha256"
	maxAppliedRecords = 1000
)

// appliedKey identifies a change by the file, the hash the agent gave and the change itself.
func appliedKey(p planned) string {
	body, _ := json.Marshal(p.c)
	return sha(append(append([]byte(p.at.key()+"\x00"), body...), 0))
}

func (f *server) appliedDir(create bool) (string, bool) {
	project, err := f.backups.projectDir(create)
	if err != nil {
		return "", false
	}
	dir := filepath.Join(project, "applied")
	if create && os.MkdirAll(dir, 0o700) != nil {
		return "", false
	}
	return dir, true
}

// wasApplied tells whether this server applied this same change and left the file with the hash
// current. It never creates the state directory.
func (f *server) wasApplied(p planned, current string) bool {
	if p.c.Op != "edit" && p.c.Op != "append" && p.c.Op != "patch" {
		return false
	}
	after, ok := f.appliedRecord(appliedKey(p))
	return ok && after == current
}

func (f *server) appliedRecord(key string) (string, bool) {
	dir, ok := f.appliedDir(false)
	if !ok {
		return "", false
	}
	body, err := os.ReadFile(filepath.Join(dir, key))
	return string(body), err == nil
}

// recordApplied saves a record: for an applied change, the hash that its call left the file with; for
// a filesystem_replace, its backup id. It prunes the records with
// the backups: those older than --backup-max-age, then the oldest beyond a fixed count.
func (f *server) recordApplied(key, value string) {
	dir, ok := f.appliedDir(true)
	if !ok {
		return
	}
	_ = os.WriteFile(filepath.Join(dir, key), []byte(value), 0o600)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type record struct {
		name string
		at   time.Time
	}
	var records []record
	for _, e := range entries {
		if info, err := e.Info(); err == nil {
			records = append(records, record{e.Name(), info.ModTime()})
		}
	}
	sort.Slice(records, func(i, j int) bool { return records[i].at.After(records[j].at) })
	for i, r := range records {
		if i >= maxAppliedRecords || time.Since(r.at) > f.opts.BackupMaxAge {
			_ = os.Remove(filepath.Join(dir, r.name))
		}
	}
}

// alreadyWritten tells whether a write finds the content it asks for in the file.
func (f *server) alreadyWritten(p planned) bool {
	if p.c.Op != "write" || p.c.Content == nil {
		return false
	}
	st, err := p.at.root.Lstat(p.at.rel)
	if err != nil || !st.Mode().IsRegular() || st.Size() > f.opts.MaxFileBytes {
		return false
	}
	data, err := readRegular(p.at)
	return err == nil && bytes.Equal(data, []byte(*p.c.Content))
}
