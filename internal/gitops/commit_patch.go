package gitops

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/is-equal/nudge/internal/contract"
)

// entry is what the index or a tree holds for a path. The zero value means that it has none.
type entry struct{ mode, sha string }

// patchCommit is a commit of the hunks of a patch. git commit runs with a temporary index that
// holds HEAD and the patch, so hooks and signing work as always and neither the work tree nor the
// staging area takes part. Afterwards the staging area is brought up to the new commit, because
// it would otherwise show the committed hunks as a staged removal.
type patchCommit struct {
	r      *repo
	before string // HEAD at the start, "" before the first commit
	dir    string
	env    []string // points git at the temporary index
	paths  []string // the paths that the patch changes
	// staged are the paths, of the whole repository, with staged changes.
	staged map[string]bool
	index  map[string]entry // the staging area at the start, for paths
	// merged is what the staging area gets for a path of the patch that has staged changes too.
	merged map[string]entry
}

func (p *patchCommit) close() { _ = os.RemoveAll(p.dir) }

// preparePatch builds the temporary index and decides what each path of the staging area needs
// after the commit. It changes nothing in the repository but adding loose objects.
func (r *repo) preparePatch(ctx context.Context, patch, before string) (*patchCommit, *contract.Error) {
	stateDir := r.s.srv.Cfg.StateDir
	if stateDir != "" {
		_ = os.MkdirAll(stateDir, 0o700)
	}
	dir, err := os.MkdirTemp(stateDir, "patch-index-")
	if err != nil {
		return nil, contract.Errorf(contract.GitCommandFailed, "could not make a temporary folder: %s", redact(err.Error()))
	}
	index := filepath.Join(dir, "index")
	p := &patchCommit{r: r, before: before, dir: dir, env: []string{"GIT_INDEX_FILE=" + index}, merged: map[string]entry{}}
	if e := p.build(ctx, patch, index); e != nil {
		p.close()
		return nil, e
	}
	return p, nil
}

func (p *patchCommit) build(ctx context.Context, patch, index string) *contract.Error {
	if e := p.readHead(ctx, index); e != nil {
		return e
	}
	if !strings.HasSuffix(patch, "\n") {
		patch += "\n"
	}
	out, e := p.r.try(ctx, spec{args: []string{"apply", "--cached", "--recount", "--whitespace=nowarn", "--no-ignore-whitespace", "-"}, stdin: patch, extraEnv: p.env})
	if e != nil {
		return e
	}
	if out.failed() {
		if strings.Contains(out.stderr, "corrupt patch") || strings.Contains(out.stderr, "No valid patches") {
			return contract.Errorf(contract.InvalidArgument, "the patch is not a valid unified diff; take it from git_get_diff with detail patch, and check that patch_truncated is false (git said: %s)", tail(out))
		}
		return contract.Errorf(contract.ContentMismatch, "the patch does not apply to HEAD, so nothing was committed; make it against HEAD, for example with git_get_diff, scope all_uncommitted and detail patch (git said: %s)", tail(out))
	}
	if p.paths, e = p.r.stagedPaths(ctx, p.env); e != nil {
		return e
	}
	if len(p.paths) == 0 {
		return contract.Errorf(contract.InvalidState, "the patch changes nothing against HEAD, so there is nothing to commit")
	}
	return p.compareIndex(ctx)
}

// readHead fills the temporary index with HEAD. It starts from a copy of the real index, whose
// file times save git from reading the whole work tree again; when that copy cannot be used, for
// example with unmerged entries, it starts from nothing.
func (p *patchCommit) readHead(ctx context.Context, index string) *contract.Error {
	if p.before == "" {
		_, e := p.r.run(ctx, spec{args: []string{"read-tree", "--empty"}, extraEnv: p.env})
		return e
	}
	out, e := p.r.read(ctx, "rev-parse", "--path-format=absolute", "--git-path", "index")
	if e != nil {
		return e
	}
	if data, err := os.ReadFile(strings.TrimRight(out.stdout, "\r\n")); err == nil && os.WriteFile(index, data, 0o600) == nil {
		out, e := p.r.try(ctx, spec{args: []string{"read-tree", "-m", p.before}, extraEnv: p.env})
		if e != nil {
			return e
		}
		if !out.failed() {
			return nil
		}
	}
	_ = os.Remove(index)
	_, e = p.r.run(ctx, spec{args: []string{"read-tree", p.before}, extraEnv: p.env})
	return e
}

// stagedPaths lists the paths where an index differs from HEAD, both names of a rename.
func (r *repo) stagedPaths(ctx context.Context, env []string) ([]string, *contract.Error) {
	raw, e := r.readAll(ctx, spec{args: []string{"diff", "--cached", "--name-only", "--no-renames", "--no-relative", "--no-ext-diff", "--ignore-submodules=none", "-z"}, extraEnv: env})
	return splitNul(raw), e
}

// compareIndex decides for each path of the patch what the staging area gets after the commit. A
// path with no staged change takes the entry of the new commit. For a path with staged changes, a
// three-way merge of HEAD, the staging area and the patch puts the patch under them; when the
// patch is in them already, the merge gives back what is staged. A conflict refuses the call.
func (p *patchCommit) compareIndex(ctx context.Context) *contract.Error {
	all, e := p.r.stagedPaths(ctx, nil)
	if e != nil {
		return e
	}
	p.staged = map[string]bool{}
	for _, path := range all {
		p.staged[path] = true
	}
	if p.index, e = p.r.indexEntries(ctx, p.paths, nil); e != nil {
		return e
	}
	var both []string
	for _, path := range p.paths {
		if p.staged[path] {
			both = append(both, path)
		}
	}
	if len(both) == 0 {
		return nil
	}
	base, e := p.r.treeEntries(ctx, p.before, both)
	if e != nil {
		return e
	}
	theirs, e := p.r.indexEntries(ctx, both, p.env)
	if e != nil {
		return e
	}
	for _, path := range both {
		merged, clean, e := p.merge(ctx, base[path], p.index[path], theirs[path])
		if e != nil {
			return e
		}
		if !clean {
			return contract.Errorf(contract.InvalidState, "the file has staged changes that the patch does not fit with, so nothing was committed; unstage it with git_unstage_files (the file on disk stays as it is) or commit what is staged first").On(path)
		}
		p.merged[path] = merged
	}
	return nil
}

func regular(e entry) bool { return e.mode == "100644" || e.mode == "100755" }

func (p *patchCommit) merge(ctx context.Context, base, ours, theirs entry) (entry, bool, *contract.Error) {
	switch {
	case ours == theirs:
		return ours, true, nil
	case !regular(base) || !regular(ours) || !regular(theirs):
		return entry{}, false, nil
	}
	merged := entry{mode: ours.mode}
	if ours.mode == base.mode {
		merged.mode = theirs.mode
	}
	switch {
	case ours.sha == base.sha:
		merged.sha = theirs.sha
		return merged, true, nil
	case theirs.sha == base.sha, ours.sha == theirs.sha:
		merged.sha = ours.sha
		return merged, true, nil
	}
	args := []string{"merge-file", "-p", "-q"}
	for _, side := range []struct{ name, sha string }{{"ours", ours.sha}, {"base", base.sha}, {"theirs", theirs.sha}} {
		blob, e := p.r.readAll(ctx, spec{args: []string{"cat-file", "blob", side.sha}})
		if e != nil {
			return entry{}, false, e
		}
		file := filepath.Join(p.dir, side.name)
		if err := os.WriteFile(file, []byte(blob), 0o600); err != nil {
			return entry{}, false, contract.Errorf(contract.GitCommandFailed, "could not write a temporary file: %s", redact(err.Error()))
		}
		args = append(args, file)
	}
	var text bytes.Buffer
	out, e := p.r.try(ctx, spec{args: args, stdout: &text, readOnly: true})
	if e != nil || out.failed() { // a conflict, or a binary file
		return entry{}, false, e
	}
	// The result goes through a file, because a spec with an empty stdin has none.
	file := filepath.Join(p.dir, "merged")
	if err := os.WriteFile(file, text.Bytes(), 0o600); err != nil {
		return entry{}, false, contract.Errorf(contract.GitCommandFailed, "could not write a temporary file: %s", redact(err.Error()))
	}
	sha, e := p.r.run(ctx, spec{args: []string{"hash-object", "-w", "--no-filters", file}})
	merged.sha = strings.TrimSpace(sha.stdout)
	return merged, e == nil, e
}

// indexEntries reads the entries of paths in an index. A path with conflicts has the mode
// "unmerged", which fits with nothing.
func (r *repo) indexEntries(ctx context.Context, paths, env []string) (map[string]entry, *contract.Error) {
	raw, e := r.readAll(ctx, spec{args: []string{"ls-files", "--stage", "-z"}, paths: paths, extraEnv: env})
	if e != nil {
		return nil, e
	}
	entries := map[string]entry{}
	for _, rec := range splitNul(raw) {
		meta, path, _ := strings.Cut(rec, "\t")
		f := strings.Fields(meta)
		if len(f) != 3 {
			continue
		}
		entries[path] = entry{f[0], f[1]}
		if f[2] != "0" {
			entries[path] = entry{"unmerged", ""}
		}
	}
	return entries, nil
}

func (r *repo) treeEntries(ctx context.Context, commit string, paths []string) (map[string]entry, *contract.Error) {
	entries := map[string]entry{}
	if commit == "" || len(paths) == 0 {
		return entries, nil
	}
	raw, e := r.readAll(ctx, spec{args: []string{"ls-tree", "-r", "-z", commit}, paths: paths})
	if e != nil {
		return nil, e
	}
	for _, rec := range splitNul(raw) {
		meta, path, _ := strings.Cut(rec, "\t")
		if f := strings.Fields(meta); len(f) == 3 {
			entries[path] = entry{f[0], f[2]}
		}
	}
	return entries, nil
}

// syncIndex brings the staging area up to the new commit, in one git command. It also covers a
// path that a hook added to the commit. A path whose entry changed since the start was staged by
// another process in between, so it stays as it is and is named in left.
func (p *patchCommit) syncIndex(ctx context.Context, head string) (left []string, e *contract.Error) {
	args := []string{"diff-tree", "-r", "--no-commit-id", "--name-only", "--no-renames", "-z"}
	if p.before == "" {
		args = append(args, "--root", head)
	} else {
		args = append(args, p.before, head)
	}
	raw, e := p.r.readAll(ctx, spec{args: args})
	if e != nil {
		return nil, e
	}
	known := map[string]bool{}
	paths := append([]string{}, p.paths...)
	for _, path := range p.paths {
		known[path] = true
	}
	for _, path := range splitNul(raw) {
		if !known[path] && !p.staged[path] {
			paths = append(paths, path)
		}
	}
	committed, e := p.r.treeEntries(ctx, head, paths)
	if e != nil {
		return nil, e
	}
	now, e := p.r.indexEntries(ctx, paths, nil)
	if e != nil {
		return nil, e
	}
	var gone, kept strings.Builder
	for _, path := range paths {
		if known[path] && now[path] != p.index[path] {
			left = append(left, path)
			continue
		}
		want := committed[path]
		if m, merged := p.merged[path]; merged {
			want = m
		}
		switch {
		case want == now[path]:
		case want == entry{}:
			fmt.Fprintf(&gone, "0 %s\t%s\x00", strings.Repeat("0", len(head)), path)
		default:
			fmt.Fprintf(&kept, "%s %s\t%s\x00", want.mode, want.sha, path)
		}
	}
	// The removals go first, so a file can take the place of a folder and the other way round.
	if lines := gone.String() + kept.String(); lines != "" {
		_, e = p.r.run(ctx, spec{args: []string{"update-index", "-z", "--index-info"}, stdin: lines})
	}
	return left, e
}

// synced runs syncIndex for a commit that landed and says in warnings what it could not do. It
// has its own time, because the call's may be over.
func (p *patchCommit) synced(callCtx context.Context, head string) []string {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(callCtx), 10*time.Second)
	defer cancel()
	left, e := p.syncIndex(ctx, head)
	switch {
	case e != nil:
		return []string{fmt.Sprintf("the commit landed, but the staging area could not be brought up to it (%s), so it shows the committed hunks as undone; unstage these paths with git_unstage_files: %s", e.Message, clip(strings.Join(p.paths, ", "), 1000))}
	case len(left) > 0:
		return []string{fmt.Sprintf("another process staged %s during the call, so the staging area keeps its version, which may lack the committed hunks; check git_get_diff with scope staged", clip(strings.Join(left, ", "), 1000))}
	}
	return nil
}

// undoRaced handles a commit of an outside process that landed between the reading of HEAD and
// the start of git commit. The new commit then has that one as its parent but the tree of the old
// HEAD, so it would undo it. HEAD goes back to the outside commit, only if it still is this
// call's commit.
func (p *patchCommit) undoRaced(ctx context.Context, head, message string) (warnings []string, e *contract.Error) {
	parent, found := p.r.firstParent(ctx, head)
	if !found || parent == p.before {
		return nil, nil
	}
	if parent == "" || !p.r.sameMessage(ctx, head, message) {
		// A post-commit hook that commits again gives this too, so it is no proof of a race.
		return []string{"HEAD is not a direct child of the commit that the call started from, because a hook or another process committed too; check git_get_log"}, nil
	}
	if _, err := p.r.run(ctx, spec{args: []string{"update-ref", "-m", "git-mcp: undo a commit that raced with another", "HEAD", parent, head}}); err != nil {
		return nil, contract.Errorf(contract.ConcurrentModification, "another process committed %s during the call, and the commit %s of this call has a tree without it; it could not be undone (%s), so check git_get_log before anything else", shortSHA(parent), shortSHA(head), err.Message)
	}
	return nil, contract.Errorf(contract.ConcurrentModification, "another process committed %s during the call, so this call's commit was undone and nothing of the other is lost; read the diff again and retry", shortSHA(parent))
}

func (r *repo) commitPatch(ctx context.Context, in commitIn, res contract.Result, before, base string) contract.Result {
	if op := r.inProgress(ctx); op != opNone {
		return contract.Fail("Operation in progress", contract.Errorf(contract.InvalidState, "a %s is in progress, so a patch cannot be committed on its own; stage with git_stage_files and commit without patch", op))
	}
	p, e := r.preparePatch(ctx, in.Patch, before)
	if e != nil {
		return contract.Fail("Nothing was committed", e)
	}
	defer p.close()
	res.Resources = append(res.Resources, p.paths...)
	if e := r.movedDuring(ctx, base); e != nil {
		return contract.Fail("HEAD moved", e)
	}
	out, e := r.try(ctx, spec{args: []string{"commit", "-F", "-"}, stdin: in.Message, extraEnv: p.env})
	if ctx.Err() != nil {
		res = r.interrupted(ctx, "commit", before, res, r.ourCommit(ctx, before, in.Message, nil))
		if data := res.Data.(map[string]any); data["commit_created"] == true {
			res.Warnings = append(res.Warnings, p.synced(ctx, data["sha"].(string))...)
		}
		return res
	}
	if e == nil && out.failed() {
		e = r.raced(ctx, r.commitFailure(ctx, out), out, base, in.Message)
	}
	if e != nil {
		res.Summary, res.Errors = "The commit failed", []*contract.Error{e}
		return res
	}
	head := r.head(ctx)
	warnings, e := p.undoRaced(ctx, head, in.Message)
	if e != nil {
		return contract.Fail("HEAD moved", e)
	}
	warnings = append(warnings, p.synced(ctx, head)...)
	res = r.committed(ctx, res, out)
	res.Warnings = append(res.Warnings, warnings...)
	listed, _ := limitList(p.paths, maxListedFiles)
	res.Data.(map[string]any)["paths"] = listed
	return res
}
