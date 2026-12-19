package fsops

import (
	"context"
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"

	"github.com/is-equal/nudge/internal/contract"
	"github.com/is-equal/nudge/internal/textdiff"
)

type diffIn struct {
	Left     string `json:"left" jsonschema:"first file or directory"`
	Right    string `json:"right" jsonschema:"second file or directory, of the same kind as left"`
	Detail   string `json:"detail,omitempty" jsonschema:"summary: counts only; files (default): names of added, removed and changed files; patch: also the unified diff of each changed text file"`
	MaxBytes int    `json:"max_bytes,omitempty" jsonschema:"size limit of the diff text in bytes; default 32768"`
}

const maxDiffFiles = 10000

func (f *server) addDiffTool() {
	contract.Add(f.s, contract.Tool{
		Name:  "filesystem_diff",
		Title: "Compare files or directories",
		Description: "Compare two files, or two directories, and show the difference. Use it to review what differs between a file and its copy or between two trees. " +
			"For two files it returns whether they are identical and, with detail patch, a unified diff. " +
			"For two directories it returns the files that were added, removed or changed, found by comparing sha256, and with detail patch the diff of each changed text file.\n\n" +
			"The diff text stops at max_bytes and then truncated is true. Binary files are compared by hash and have no diff. Symlinks are ignored.",
		Effect:     contract.ReadOnly,
		Idempotent: true,
	}, contract.Schema[diffIn](
		contract.At("detail", contract.Enum("summary", "files", "patch")),
		contract.At("max_bytes", contract.Range(1, float64(f.opts.MaxFileBytes))),
	), f.diff)
}

func (f *server) diff(ctx context.Context, c *contract.Call, in diffIn) contract.Result {
	left, e := f.locateReadable(reading(c), in.Left)
	if e != nil {
		return contract.Fail("Invalid path", e)
	}
	right, e := f.locateReadable(reading(c), in.Right)
	if e != nil {
		return contract.Fail("Invalid path", e)
	}
	for _, l := range []loc{left, right} {
		if e := f.guardSecret(l); e != nil {
			return contract.Fail("Secret file", e)
		}
	}
	ls, e := f.statDiff(left, in.Left)
	if e != nil {
		return contract.Fail("Cannot compare", e)
	}
	rs, e := f.statDiff(right, in.Right)
	if e != nil {
		return contract.Fail("Cannot compare", e)
	}
	d := &differ{f: f, hash: f.newHasher(ctx), ctx: ctx, detail: or2(in.Detail, "files"), budget: min(or(in.MaxBytes, defaultReadBytes), f.responseBudget()-envelopeReserve)}
	var res contract.Result
	switch {
	case ls.IsDir() != rs.IsDir():
		return contract.Fail("Cannot compare", contract.Errorf(contract.InvalidArgument, "left and right must both be files or both be directories"))
	case ls.IsDir():
		res = d.dirs(left, right)
	default:
		res = d.files(left, right)
	}
	res.Resources = []string{f.display(left), f.display(right)}
	return res
}

func or2(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

func (f *server) statDiff(l loc, given string) (fs.FileInfo, *contract.Error) {
	st, err := l.root.Stat(l.rel)
	if err != nil {
		return nil, fsError(err, given)
	}
	return st, nil
}

type differ struct {
	f         *server
	ctx       context.Context
	hash      *hasher
	detail    string
	budget    int
	truncated bool
	// secret counts the secret files that a directory comparison left out.
	secret int
}

// text reads a file for a diff. A binary or oversize file gives ok false and its hash.
func (d *differ) text(l loc) (data []byte, sum string, ok bool, e *contract.Error) {
	file, st, err := openRead(l)
	if err != nil {
		return nil, "", false, fsError(err, d.f.display(l))
	}
	file.Close()
	if st.Size() > d.f.opts.MaxFileBytes {
		sum, err := d.hash.sum(l)
		if err != nil {
			return nil, "", false, fsError(err, d.f.display(l))
		}
		return nil, sum, false, nil
	}
	data, err = readRegular(l)
	if err != nil {
		return nil, "", false, fsError(err, d.f.display(l))
	}
	return data, sha(data), looksText(data[:min(len(data), sniffBytes)], len(data) > sniffBytes), nil
}

func (d *differ) files(left, right loc) contract.Result {
	ld, lsum, lok, e := d.text(left)
	if e != nil {
		return contract.Fail("Cannot compare", e)
	}
	rd, rsum, rok, e := d.text(right)
	if e != nil {
		return contract.Fail("Cannot compare", e)
	}
	data := map[string]any{"kind": "file", "identical": lsum == rsum, "left_sha256": lsum, "right_sha256": rsum}
	res := contract.OK("The files are identical", data)
	if lsum == rsum {
		return res
	}
	res.Summary = "The files differ"
	if d.detail != "patch" {
		return res
	}
	if !lok || !rok {
		res.Warnings = []string{"a file is binary or over the file limit, so there is no diff; the hashes show that they differ"}
		return res
	}
	data["diff"], data["truncated"] = d.fit(textdiff.Diff(d.f.display(left), ld, d.f.display(right), rd))
	return res
}

func (d *differ) fit(diff []byte) (string, bool) {
	text, cut := fitLines(string(diff), max(d.budget, 0))
	d.budget -= jsonLen(text)
	if cut {
		d.budget, d.truncated = 0, true
	}
	return text, cut
}

// tree maps the relative path of each regular file to its location. bad lists the entries that
// could not be read, so the caller does not mistake them for missing files.
func (d *differ) tree(root loc) (files map[string]loc, bad []string, e *contract.Error) {
	files = map[string]loc{}
	secretAt := d.f.walkSecret(root)
	base := filepath.FromSlash(root.fsPath())
	err := fs.WalkDir(root.root.FS(), root.fsPath(), func(p string, e fs.DirEntry, err error) error {
		rel, _ := filepath.Rel(base, filepath.FromSlash(p))
		if err != nil {
			bad = append(bad, filepath.ToSlash(rel))
			return nil
		}
		if p != root.fsPath() && skipped(e, nil) {
			return skipEntry(e)
		}
		if !e.Type().IsRegular() {
			return nil
		}
		if at := (loc{root: root.root, dir: root.dir, rel: filepath.FromSlash(p)}); secretAt(at) {
			d.secret++
			return nil
		}
		if len(files) >= maxDiffFiles {
			return fmt.Errorf("too many files")
		}
		files[filepath.ToSlash(rel)] = loc{root: root.root, dir: root.dir, rel: filepath.FromSlash(p)}
		return nil
	})
	if err != nil {
		return nil, nil, limited("a directory has too many files", fmt.Sprintf("%d files per compared directory", maxDiffFiles), "", "compare a subdirectory")
	}
	return files, bad, nil
}

func under(name string, bad []string) bool {
	for _, b := range bad {
		if b == "." || name == b || strings.HasPrefix(name, b+"/") {
			return true
		}
	}
	return false
}

func (d *differ) dirs(left, right loc) contract.Result {
	lt, lbad, e := d.tree(left)
	if e != nil {
		return contract.Fail("Cannot compare", e)
	}
	rt, rbad, e := d.tree(right)
	if e != nil {
		return contract.Fail("Cannot compare", e)
	}
	bad := append(lbad, rbad...)
	var added, removed, changed []string
	for name := range rt {
		if _, ok := lt[name]; !ok && !under(name, bad) {
			added = append(added, name)
		}
	}
	for name, l := range lt {
		if d.ctx.Err() != nil {
			return contract.Fail("Stopped", contract.Errorf(contract.OperationTimeout, "the call ended before the comparison did"))
		}
		if under(name, bad) {
			continue
		}
		r, ok := rt[name]
		if !ok {
			removed = append(removed, name)
			continue
		}
		diff, ok, err := d.differs(l, r)
		switch {
		case err != nil:
			return contract.Fail("Cannot compare", fsError(err, d.f.display(l)))
		case !ok:
			bad = append(bad, name)
		case diff:
			changed = append(changed, name)
		}
	}
	sort.Strings(added)
	sort.Strings(removed)
	sort.Strings(changed)
	sort.Strings(bad)
	data := map[string]any{"kind": "directory", "identical": len(added)+len(removed)+len(changed)+len(bad) == 0,
		"added_count": len(added), "removed_count": len(removed), "changed_count": len(changed), "unreadable_count": len(bad)}
	res := contract.OK(fmt.Sprintf("%d added, %d removed, %d changed", len(added), len(removed), len(changed)), data)
	for i, name := range bad {
		if i == maxUnreadableShown {
			break
		}
		res.Errors = append(res.Errors, contract.Errorf(contract.PermissionDenied, "cannot be read, so it was not compared").On(name))
	}
	if d.secret > 0 {
		res.Warnings = append(res.Warnings, secretsLeftOut(d.secret, "compared"))
	}
	if d.detail == "summary" {
		return res
	}
	data["added"], data["removed"], data["changed"] = d.cap(added), d.cap(removed), d.cap(changed)
	data["unreadable"] = bad
	if len(added) > d.f.opts.MaxResults || len(removed) > d.f.opts.MaxResults || len(changed) > d.f.opts.MaxResults {
		d.truncated = true
	}
	if d.detail == "patch" {
		data["diffs"] = d.patches(left, right, changed, lt, rt)
	}
	data["truncated"] = d.truncated
	return res
}

func (d *differ) cap(names []string) []string {
	if names == nil {
		return []string{}
	}
	return names[:min(len(names), d.f.opts.MaxResults)]
}

// differs compares two files. Files of different sizes differ without a hash. ok is false when
// one of them cannot be read. err is set when the call must stop: its time or its hashing budget
// is used up.
func (d *differ) differs(l, r loc) (diff, ok bool, err error) {
	ls, lerr := l.root.Lstat(l.rel)
	rs, rerr := r.root.Lstat(r.rel)
	if lerr == nil && rerr == nil && ls.Size() != rs.Size() {
		return true, true, nil
	}
	lsum, lerr := d.hash.sum(l)
	if stopsCall(lerr) {
		return false, false, lerr
	}
	rsum, rerr := d.hash.sum(r)
	if stopsCall(rerr) {
		return false, false, rerr
	}
	if lerr != nil || rerr != nil {
		return false, false, nil
	}
	return lsum != rsum, true, nil
}

func (d *differ) patches(left, right loc, changed []string, lt, rt map[string]loc) []map[string]any {
	out := []map[string]any{}
	for _, name := range changed {
		if d.ctx.Err() != nil {
			d.truncated = true
			break
		}
		ld, _, lok, e1 := d.text(lt[name])
		rd, _, rok, e2 := d.text(rt[name])
		if e1 != nil || e2 != nil || !lok || !rok {
			continue
		}
		if d.budget <= 0 {
			d.truncated = true
			break
		}
		text, cut := d.fit(textdiff.Diff(name, ld, name, rd))
		out = append(out, map[string]any{"path": name, "diff": text, "truncated": cut})
	}
	return out
}
