package fsops

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/is-equal/nudge/internal/contract"
)

const (
	maxCopyFiles     = 1000
	maxCopyFileBytes = 64 << 20
)

// outcome is what one change did, or would do in a preview.
type outcome struct {
	change    string
	shaBefore string
	shaAfter  string
	risks     []string
	// note explains a result that the agent might not expect, such as a change that was already there.
	note string
	// before and after hold the text of a file change, for the diff of a preview.
	before, after []byte
	isText        bool
}

// runner runs changes on a world. It is the same code for a preview and for an apply.
type runner struct {
	f        *server
	w        world
	warnings []string
}

func (r *runner) run(p planned) (outcome, *contract.Error) {
	if e := r.f.guardPaths(p); e != nil {
		return outcome{}, e
	}
	if e := r.guardTree(p); e != nil {
		return outcome{}, e
	}
	if e := r.guardLookalike(p); e != nil {
		return outcome{}, e
	}
	switch p.c.Op {
	case "write":
		return r.write(p)
	case "edit":
		return r.rewrite(p, func(text string) (string, *contract.Error) { return applyEdits(text, p.c.Edits, r.f.opts.MaxFileBytes) })
	case "append":
		return r.rewrite(p, func(text string) (string, *contract.Error) { return appendText(text, *p.c.Content), nil })
	case "patch":
		return r.rewrite(p, func(text string) (string, *contract.Error) {
			out, warnings, e := applyPatch(text, p.c.Patch)
			r.warnings = append(r.warnings, warnings...)
			return out, e
		})
	case "mkdir":
		return r.mkdir(p)
	case "move":
		return r.move(p)
	case "copy":
		return r.copy(p)
	}
	return r.delete(p)
}

func (r *runner) target(p planned) string { return r.f.display(p.at) }

// statOf returns the info of l, or exists false when it is missing.
func (r *runner) statOf(l loc) (st info, exists bool, e *contract.Error) {
	st, err := r.w.stat(l)
	switch {
	case err == nil:
		return st, true, nil
	case isMissing(err):
		return info{}, false, nil
	}
	return info{}, false, fsError(err, r.f.display(l))
}

func (r *runner) write(p planned) (outcome, *contract.Error) {
	content := []byte(*p.c.Content)
	st, exists, e := r.statOf(p.at)
	if e != nil {
		return outcome{}, e
	}
	out := outcome{change: "created", after: content, isText: true, shaAfter: sha(content)}
	mode := fs.FileMode(0o644)
	if exists {
		if e := r.requireFile(p.at, st); e != nil {
			return outcome{}, e
		}
		if p.c.MustNotExist {
			return outcome{}, contract.Errorf(contract.ResourceAlreadyExists, "the file already exists and must_not_exist is set").On(r.target(p))
		}
		old, e := r.readLimited(p.at, st)
		if e != nil {
			return outcome{}, e
		}
		out.before, out.shaBefore, out.change = old, sha(old), "modified"
		out.risks = []string{"overwrites an existing file"}
		mode = st.mode.Perm()
		if bytes.Equal(old, content) {
			out.change, out.note = "unchanged", alreadyNote
			return out, nil
		}
	}
	if err := r.w.write(p.at, content, mode); err != nil {
		return outcome{}, fsError(err, r.target(p))
	}
	return out, nil
}

func (r *runner) requireFile(l loc, st info) *contract.Error {
	switch st.kind {
	case kindFile:
		return nil
	case kindSymlink:
		return contract.Errorf(contract.InvalidState, "the path is a symlink; use the path of the real file").On(r.f.display(l))
	case kindDir:
		return contract.Errorf(contract.InvalidState, "the path is a directory, not a file").On(r.f.display(l))
	}
	return contract.Errorf(contract.UnsupportedContent, "the path is not a regular file").On(r.f.display(l))
}

func (r *runner) readLimited(l loc, st info) ([]byte, *contract.Error) {
	if st.size > r.f.opts.MaxFileBytes {
		return nil, limited(fmt.Sprintf("the file has %d bytes", st.size), r.f.fileLimit(), "--max-file-bytes", "change it with a patch of a smaller part, or raise the limit when you start the server").On(r.f.display(l))
	}
	data, err := r.w.read(l)
	if err != nil {
		return nil, fsError(err, r.f.display(l))
	}
	return data, nil
}

// rewrite reads a text file, changes its text and writes it back with its mode.
func (r *runner) rewrite(p planned, transform func(string) (string, *contract.Error)) (outcome, *contract.Error) {
	st, exists, e := r.statOf(p.at)
	switch {
	case e != nil:
		return outcome{}, e
	case !exists:
		msg := "the file does not exist"
		if p.c.Op == "append" {
			msg += "; create it with op write"
		}
		return outcome{}, contract.Errorf(contract.ResourceNotFound, "%s", msg).On(r.target(p))
	}
	if e := r.requireFile(p.at, st); e != nil {
		return outcome{}, e
	}
	old, e := r.readLimited(p.at, st)
	if e != nil {
		return outcome{}, e
	}
	if !looksText(old[:min(len(old), sniffBytes)], len(old) > sniffBytes) {
		return outcome{}, contract.Errorf(contract.UnsupportedContent, "the file is binary or not UTF-8, so it cannot be edited as text").On(r.target(p))
	}
	if r.f.wasApplied(p, sha(old)) {
		note := alreadyNote
		if p.c.Op == "append" {
			note = appendedNote
		}
		return outcome{change: "unchanged", note: note, before: old, after: old, isText: true, shaBefore: sha(old), shaAfter: sha(old)}, nil
	}
	text, e := transform(string(old))
	if e != nil {
		return outcome{}, e.On(r.target(p))
	}
	out := outcome{change: "modified", before: old, after: []byte(text), isText: true, shaBefore: sha(old), shaAfter: sha([]byte(text))}
	if text == string(old) {
		out.change, out.note = "unchanged", alreadyNote
		return out, nil
	}
	if int64(len(text)) > r.f.opts.MaxFileBytes {
		return outcome{}, limited(fmt.Sprintf("the result has %d bytes", len(text)), r.f.fileLimit(), "--max-file-bytes", "make a smaller change, or split the file").On(r.target(p))
	}
	if err := r.w.write(p.at, []byte(text), st.mode.Perm()); err != nil {
		return outcome{}, fsError(err, r.target(p))
	}
	return out, nil
}

func (r *runner) mkdir(p planned) (outcome, *contract.Error) {
	st, exists, e := r.statOf(p.at)
	switch {
	case e != nil:
		return outcome{}, e
	case exists && st.kind == kindDir:
		return outcome{change: "unchanged"}, nil
	case exists:
		return outcome{}, contract.Errorf(contract.ResourceAlreadyExists, "a file already exists at this path").On(r.target(p))
	}
	if err := r.w.mkdirAll(p.at); err != nil {
		return outcome{}, fsError(err, r.target(p))
	}
	return outcome{change: "created"}, nil
}

// destination holds what a move or a copy finds at its target.
type destination struct {
	exists bool
	// same is true when the target is the source under another name, as in a rename that only
	// changes the case on a case-insensitive disk.
	same  bool
	kind  kind
	risks []string
}

func (r *runner) sameFile(a, b loc) bool {
	if !strings.EqualFold(a.rel, b.rel) || a.dir != b.dir {
		return false
	}
	sa, err1 := a.root.Lstat(a.rel)
	sb, err2 := b.root.Lstat(b.rel)
	return err1 == nil && err2 == nil && os.SameFile(sa, sb)
}

// overlaps decides by file identity, not by name, whether one path is the other or contains it.
// Names can differ in case on a case-insensitive disk and still be the same directory.
func (r *runner) overlaps(source, target loc) bool {
	ts, err := target.root.Lstat(target.rel)
	if err == nil && r.hasAncestor(source, ts) {
		return true
	}
	ss, err := source.root.Lstat(source.rel)
	return err == nil && target.parent().rel != target.rel && r.hasAncestor(target.parent(), ss)
}

// hasAncestor reports whether l or one of its parents up to the root is the file fi.
func (r *runner) hasAncestor(l loc, fi os.FileInfo) bool {
	for {
		if st, err := l.root.Lstat(l.rel); err == nil && os.SameFile(st, fi) {
			return true
		}
		if l.isRoot() {
			return false
		}
		l = l.parent()
	}
}

// destination checks the target of a move or a copy and says what it replaces. It refuses a
// target that is the source, above it or below it, because replacing that would delete the source.
func (r *runner) destination(p planned) (d destination, e *contract.Error) {
	refuse := func(msg string) *contract.Error {
		return contract.Errorf(contract.InvalidArgument, "%s", msg).On(r.f.display(p.to))
	}
	switch {
	case p.at.isRoot() || p.to.isRoot():
		return d, refuse("the root itself cannot be the source or the target")
	case p.at.key() == p.to.key() || p.to.within(p.at) || p.at.within(p.to):
		return d, refuse("the target is the source, or lies above or inside it")
	}
	st, exists, e := r.statOf(p.to)
	if e != nil {
		return d, e
	}
	same := exists && r.sameFile(p.at, p.to)
	switch {
	case same && p.c.Op == "copy":
		return d, refuse("the target is the same file as the source")
	case same:
		return destination{exists: true, same: true, kind: st.kind}, nil
	case r.overlaps(p.at, p.to):
		return d, refuse("the target is the source, or lies above or inside it")
	case !exists:
		return d, nil
	}
	d = destination{exists: true, kind: st.kind}
	if !p.c.Overwrite {
		return d, contract.Errorf(contract.ResourceAlreadyExists, "the target exists; set overwrite to replace it").On(r.f.display(p.to))
	}
	d.risks = []string{fmt.Sprintf("overwrites an existing %s", st.kind)}
	if st.kind == kindDir {
		if names, _ := r.w.readdir(p.to); len(names) > 0 {
			if e := r.f.s.RequireDestructive("replacing a directory"); e != nil {
				return d, e.On(r.f.display(p.to))
			}
		}
	}
	return d, nil
}

func (r *runner) move(p planned) (outcome, *contract.Error) {
	src, exists, e := r.statOf(p.at)
	switch {
	case e != nil:
		return outcome{}, e
	case !exists:
		return outcome{}, contract.Errorf(contract.ResourceNotFound, "the source does not exist").On(r.target(p))
	}
	dest, e := r.destination(p)
	if e != nil {
		return outcome{}, e
	}
	out := outcome{change: "moved", risks: dest.risks}
	if src.kind == kindFile && src.size <= r.f.opts.MaxFileBytes {
		data, err := r.w.read(p.at)
		if err != nil {
			return outcome{}, fsError(err, r.target(p))
		}
		out.shaBefore, out.shaAfter = sha(data), sha(data)
	}
	if dest.exists && !dest.same && !(dest.kind == kindFile && src.kind == kindFile) {
		if err := r.w.removeAll(p.to); err != nil {
			return outcome{}, fsError(err, r.f.display(p.to))
		}
	}
	stats, e := r.relocate(p)
	if e != nil {
		return outcome{}, e
	}
	out.risks = append(out.risks, outsideRisks(stats)...)
	return out, nil
}

func outsideRisks(s copyStats) []string {
	var risks []string
	for _, p := range s.outside {
		risks = append(risks, "symlink "+p+" points outside the root after the copy")
	}
	return risks
}

func (r *runner) relocate(p planned) (copyStats, *contract.Error) {
	var stats copyStats
	if p.at.dir == p.to.dir {
		if err := r.w.rename(p.at, p.to); err != nil {
			return stats, fsError(err, r.target(p))
		}
		return stats, nil
	}
	if e := r.copyTree(p.at, p.to, &stats); e != nil {
		return stats, e
	}
	if stats.skipped > 0 {
		return stats, contract.Errorf(contract.InvalidState, "the source holds %d entries that cannot be copied, such as pipes or devices, so it was not removed", stats.skipped).On(r.target(p))
	}
	if err := r.w.removeAll(p.at); err != nil {
		return stats, fsError(err, r.target(p))
	}
	return stats, nil
}

func (r *runner) copy(p planned) (outcome, *contract.Error) {
	src, exists, e := r.statOf(p.at)
	switch {
	case e != nil:
		return outcome{}, e
	case !exists:
		return outcome{}, contract.Errorf(contract.ResourceNotFound, "the source does not exist").On(r.target(p))
	case src.kind == kindDir && !p.c.Recursive:
		return outcome{}, contract.Errorf(contract.InvalidState, "the source is a directory; set recursive to copy it with its content").On(r.target(p))
	case src.kind == kindSymlink:
		return outcome{}, contract.Errorf(contract.InvalidState, "the source is a symlink; copy the real file").On(r.target(p))
	}
	dest, e := r.destination(p)
	if e != nil {
		return outcome{}, e
	}
	if dest.exists && dest.kind != src.kind {
		return outcome{}, contract.Errorf(contract.InvalidState, "the target is a %s and the source is a %s", dest.kind, src.kind).On(r.f.display(p.to))
	}
	risks := dest.risks
	if dest.exists && src.kind == kindDir {
		risks = []string{"merges into an existing directory and overwrites files with the same name"}
	}
	var stats copyStats
	if e := r.copyTree(p.at, p.to, &stats); e != nil {
		return outcome{}, e
	}
	out := outcome{change: "copied", risks: append(risks, outsideRisks(stats)...)}
	if src.kind == kindFile {
		out.shaBefore = r.hashOf(p.at)
		out.shaAfter = out.shaBefore
	}
	return out, nil
}

func (r *runner) hashOf(l loc) string {
	data, err := r.w.read(l)
	if err != nil {
		return ""
	}
	return sha(data)
}

type copyStats struct {
	files, skipped int
	// outside lists copied symlinks whose text now points outside the root.
	outside []string
}

// leavesRoot reports whether a symlink at l with the given text points outside its root, judged
// from the text alone. The link is never followed.
func leavesRoot(l loc, target string) bool {
	rel := target
	if filepath.IsAbs(target) {
		var err error
		if rel, err = filepath.Rel(l.dir, target); err != nil {
			return true
		}
	} else {
		rel = filepath.Join(filepath.Dir(l.rel), target)
	}
	return rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func (r *runner) copyTree(from, to loc, stats *copyStats) *contract.Error {
	st, err := r.w.stat(from)
	if err != nil {
		return fsError(err, r.f.display(from))
	}
	if e := r.f.guardLoc(to, true); e != nil {
		return e
	}
	if st.kind == kindDir {
		if at, err := to.root.Lstat(to.rel); err == nil && at.Mode()&os.ModeSymlink != 0 {
			return contract.Errorf(contract.PathNotAllowed, "writing through a symlinked directory is not allowed").On(r.f.display(to))
		}
	}
	switch st.kind {
	case kindOther:
		stats.skipped++
		r.warnings = append(r.warnings, fmt.Sprintf("skipped %s, which is not a regular file, directory or symlink", r.f.display(from)))
		return nil
	case kindSymlink:
		target, err := r.w.readlink(from)
		if err == nil {
			err = r.w.symlink(target, to)
		}
		if err == nil && leavesRoot(to, target) {
			stats.outside = append(stats.outside, r.f.display(to))
			r.warnings = append(r.warnings, fmt.Sprintf("the symlink %s was copied as it was and now points outside the root", r.f.display(to)))
		}
		if err != nil {
			return fsError(err, r.f.display(from))
		}
		return nil
	case kindFile:
		return r.copyFile(from, to, st, stats)
	}
	if err := r.w.mkdirAll(to); err != nil {
		return fsError(err, r.f.display(to))
	}
	names, err := r.w.readdir(from)
	if err != nil {
		return fsError(err, r.f.display(from))
	}
	for _, name := range names {
		if e := r.copyTree(from.child(name), to.child(name), stats); e != nil {
			return e
		}
	}
	return nil
}

func (r *runner) copyFile(from, to loc, st info, stats *copyStats) *contract.Error {
	if stats.files++; stats.files > maxCopyFiles {
		return limited("the copy has too many files", fmt.Sprintf("%d files per copy", maxCopyFiles), "", "copy the subdirectories in separate changes").On(r.f.display(from))
	}
	if st.size > maxCopyFileBytes {
		return limited(fmt.Sprintf("the file has %d bytes", st.size), fmt.Sprintf("%d bytes per copied file", maxCopyFileBytes), "", "leave this file out of the copy, or move it instead").On(r.f.display(from))
	}
	data, err := r.w.read(from)
	if err != nil {
		return fsError(err, r.f.display(from))
	}
	if err := r.w.write(to, data, st.mode.Perm()); err != nil {
		return fsError(err, r.f.display(to))
	}
	return nil
}

func (r *runner) delete(p planned) (outcome, *contract.Error) {
	st, exists, e := r.statOf(p.at)
	switch {
	case e != nil:
		return outcome{}, e
	case !exists:
		return outcome{}, contract.Errorf(contract.ResourceNotFound, "the path does not exist").On(r.target(p))
	case p.at.isRoot():
		return outcome{}, contract.Errorf(contract.InvalidArgument, "the root itself cannot be deleted").On(r.target(p))
	case st.kind == kindDir:
		return r.deleteDir(p)
	}
	out := outcome{change: "deleted", risks: []string{"deletes a file"}}
	if st.kind == kindFile && st.size <= r.f.opts.MaxFileBytes {
		if data, err := r.w.read(p.at); err == nil {
			out.before, out.shaBefore = data, sha(data)
			out.isText = looksText(data[:min(len(data), sniffBytes)], len(data) > sniffBytes)
		}
	}
	if err := r.w.remove(p.at); err != nil {
		return outcome{}, fsError(err, r.target(p))
	}
	return out, nil
}

func (r *runner) deleteDir(p planned) (outcome, *contract.Error) {
	names, err := r.w.readdir(p.at)
	if err != nil {
		return outcome{}, fsError(err, r.target(p))
	}
	if p.c.Recursive {
		if e := r.f.s.RequireDestructive("recursive directory deletion"); e != nil {
			return outcome{}, e.On(r.target(p))
		}
		files := r.countFiles(p.at)
		out := outcome{change: "deleted", risks: []string{fmt.Sprintf("deletes a directory with %d files", files)}}
		if err := r.w.removeAll(p.at); err != nil {
			return outcome{}, fsError(err, r.target(p))
		}
		return out, nil
	}
	if len(names) > 0 {
		return outcome{}, contract.Errorf(contract.InvalidState, "the directory is not empty; set recursive to delete it with its content").On(r.target(p))
	}
	if err := r.w.remove(p.at); err != nil {
		return outcome{}, fsError(err, r.target(p))
	}
	return outcome{change: "deleted", risks: []string{"deletes an empty directory"}}, nil
}

func (r *runner) countFiles(l loc) int {
	st, err := r.w.stat(l)
	if err != nil || st.kind != kindDir {
		return 1
	}
	names, _ := r.w.readdir(l)
	total := 0
	for _, name := range names {
		total += r.countFiles(l.child(name))
	}
	return total
}
