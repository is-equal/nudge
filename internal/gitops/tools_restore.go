package gitops

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/is-equal/nudge/internal/contract"
)

// The statuses of a path in the result of git_restore_files. They are stable: an agent branches
// on them, never on the message.
const (
	restored      = "restored"
	unchanged     = "unchanged"
	notInSource   = "not_in_source"
	stagedDiffers = "staged_differs"
	conflicted    = "conflicted"
	secretFile    = "secret"
	notAFile      = "not_a_file"
	restoreFailed = "failed"
)

type restoreFilesIn struct {
	target
	Paths  []string `json:"paths,omitempty" jsonschema:"files to bring back, relative to the repository top level, 1 to 200; with backup, default every file of the backup"`
	Source string   `json:"source,omitempty" jsonschema:"commit, branch or tag whose content the files get; default HEAD; not with backup"`
	Backup string   `json:"backup,omitempty" jsonschema:"id of the backup of an earlier call: puts the files back as they were before that call, which undoes it"`
}

type restoreResult struct {
	Path   string `json:"path"`
	OK     bool   `json:"ok"`
	Status string `json:"status"`
	*contract.ItemError
}

// restoreFiles gives files the content of a commit, in the working tree and in the staging area.
// It first copies what the working tree has to a backup in the state directory, so the call can
// be undone and nothing of it stays in the repository.
func (s *service) restoreFiles(ctx context.Context, _ *contract.Call, r *repo, in restoreFilesIn) contract.Result {
	paths, e := r.repoPaths(in.Paths)
	if e != nil {
		return contract.Fail("Invalid arguments", e)
	}
	switch {
	case in.Backup != "" && in.Source != "":
		return contract.Fail("Invalid arguments", contract.Errorf(contract.InvalidArgument, "give source or backup, not both"))
	case in.Backup != "":
		return s.restoreFromBackup(ctx, r, in.Backup, paths)
	case len(paths) == 0:
		return contract.Fail("Invalid arguments", contract.Errorf(contract.InvalidArgument, "give the paths to restore"))
	}
	head := r.head(ctx)
	if head == "" {
		return contract.Fail("No commit yet", contract.Errorf(contract.InvalidState, "the repository has no commit, so there is no content to bring back"))
	}
	source, e := r.commitOf(ctx, firstNonEmpty(in.Source, "HEAD"))
	if e != nil {
		return contract.Fail("Invalid source", e)
	}
	plan, e := r.planRestore(ctx, paths, source)
	if e != nil {
		return contract.Fail("Could not compare the files", e)
	}
	res := contract.Result{Resources: append([]string{r.display()}, paths...)}
	data := map[string]any{"semantics": contract.Independent, "source": source}
	var todo []string
	for _, p := range plan {
		if p.Status == restored {
			todo = append(todo, p.Path)
		}
	}
	if len(todo) > 0 {
		backup, e := r.saveBackup(ctx, head, todo)
		if e != nil {
			return contract.Fail("Could not save the backup, so nothing was changed", e)
		}
		data["backup"] = s.backupNote(backup)
		failed := map[string]*contract.Error{}
		if _, err := r.run(ctx, spec{args: []string{"checkout", source}, paths: todo}); err != nil && len(todo) == 1 {
			failed[todo[0]] = err
		} else if err != nil {
			for _, p := range todo {
				if _, err := r.run(ctx, spec{args: []string{"checkout", source}, paths: []string{p}}); err != nil {
					failed[p] = err
				}
			}
		}
		for i, p := range plan {
			if err := failed[p.Path]; err != nil {
				plan[i] = restoreResult{Path: p.Path, Status: restoreFailed, ItemError: contract.AsItem(err)}
			}
		}
	}
	return finishRestore(res, data, plan, shortSHA(source))
}

// planRestore decides for each path what the call does with it, and changes nothing.
func (r *repo) planRestore(ctx context.Context, paths []string, source string) ([]restoreResult, *contract.Error) {
	inSource, e := r.treeEntries(ctx, source, paths)
	if e != nil {
		return nil, e
	}
	index, e := r.indexEntries(ctx, paths, nil)
	if e != nil {
		return nil, e
	}
	differs := func(args ...string) (map[string]bool, *contract.Error) {
		args = append([]string{"diff", "--name-only", "--no-renames", "--no-relative", "--no-ext-diff", "--ignore-submodules=none", "-z"}, args...)
		raw, e := r.readAll(ctx, spec{args: args, paths: paths})
		set := map[string]bool{}
		for _, p := range splitNul(raw) {
			set[p] = true
		}
		return set, e
	}
	treeVsSource, e := differs(source)
	if e != nil {
		return nil, e
	}
	indexVsSource, e := differs("--cached", source)
	if e != nil {
		return nil, e
	}
	treeVsIndex, e := differs()
	if e != nil {
		return nil, e
	}
	indexVsHead, e := differs("--cached", "HEAD")
	if e != nil {
		return nil, e
	}
	secrets := r.secrets(ctx)
	seen := map[string]bool{}
	var plan []restoreResult
	refuse := func(p, status string, err *contract.Error) {
		plan = append(plan, restoreResult{Path: p, Status: status, ItemError: contract.AsItem(err)})
	}
	for _, p := range paths {
		p = filepath.ToSlash(p)
		if seen[p] {
			continue
		}
		seen[p] = true
		src, ok := inSource[p]
		info, statErr := os.Lstat(filepath.Join(r.top, filepath.FromSlash(p)))
		switch {
		case secrets.Err() != nil || secrets.Match(p):
			refuse(p, secretFile, r.secretRefusal(ctx, p))
		case (statErr == nil && info.IsDir()) || (ok && src.mode == "160000"):
			refuse(p, notAFile, contract.Errorf(contract.InvalidArgument, "%s is a directory or a submodule; name the files", p))
		case !ok:
			refuse(p, notInSource, contract.Errorf(contract.ResourceNotFound,
				"%s is not in %s, so there is no content to bring back; if the file is new and must go, delete it with the file tools, which keep a backup", p, shortSHA(source)))
		case index[p].mode == "unmerged":
			refuse(p, conflicted, contract.Errorf(contract.InvalidState, "%s has a conflict; settle it with git_resolve_conflicts, or abort the operation", p))
		case treeVsIndex[p] && indexVsHead[p]:
			refuse(p, stagedDiffers, contract.Errorf(contract.InvalidState,
				"%s has a staged version that differs from the file, and the backup keeps only the file; unstage it with git_unstage_files, or stage the file, and call again", p))
		case !treeVsSource[p] && !indexVsSource[p]:
			plan = append(plan, restoreResult{Path: p, OK: true, Status: unchanged})
		default:
			plan = append(plan, restoreResult{Path: p, OK: true, Status: restored})
		}
	}
	return plan, nil
}

// restoreFromBackup puts files back as a backup has them, in the working tree only: the staging
// area stays as it is, so the changes that an earlier call discarded come back as they were,
// unstaged. It first saves what the files have now.
func (s *service) restoreFromBackup(ctx context.Context, r *repo, id string, paths []string) contract.Result {
	m, store, e := r.loadBackup(ctx, id)
	if e != nil {
		return contract.Fail("Backup not found", e)
	}
	defer store.Close()
	tree, err := os.OpenRoot(r.top)
	if err != nil {
		return contract.Fail("Could not open the repository", contract.Errorf(contract.PermissionDenied, "%s", redact(err.Error())))
	}
	defer tree.Close()
	inBackup := map[string]int{}
	all := len(paths) == 0
	for i, f := range m.Files {
		if clean, e := r.repoPath(f.Path); e == nil && filepath.ToSlash(clean) == f.Path {
			inBackup[f.Path] = i
			if all {
				paths = append(paths, f.Path)
			}
		}
	}
	paths = uniquePaths(paths)
	if len(paths) == 0 {
		return contract.Fail("Empty backup", contract.Errorf(contract.ResourceNotFound, "the backup %s has no file", id).On(id))
	}
	secrets := r.secrets(ctx)
	var plan []restoreResult
	var todo []string
	refuse := func(p, status string, err *contract.Error) {
		plan = append(plan, restoreResult{Path: p, Status: status, ItemError: contract.AsItem(err)})
	}
	for _, p := range paths {
		i, ok := inBackup[p]
		info, statErr := tree.Lstat(filepath.FromSlash(p))
		switch {
		case secrets.Err() != nil || secrets.Match(p):
			refuse(p, secretFile, r.secretRefusal(ctx, p))
		case statErr == nil && info.IsDir():
			refuse(p, notAFile, contract.Errorf(contract.InvalidArgument, "%s is a directory; name the files", p))
		case !ok:
			refuse(p, notInSource, contract.Errorf(contract.ResourceNotFound, "%s is not in the backup %s", p, id))
		case !m.Files[i].Existed:
			refuse(p, notInSource, contract.Errorf(contract.ResourceNotFound,
				"%s did not exist when the backup was made, so there is no content to bring back; if the file must go, delete it with the file tools, which keep a backup", p))
		case sameAsCopy(tree, m.Files[i], store, i):
			plan = append(plan, restoreResult{Path: p, OK: true, Status: unchanged})
		default:
			plan = append(plan, restoreResult{Path: p, OK: true, Status: restored})
			todo = append(todo, p)
		}
	}
	res := contract.Result{Resources: append([]string{r.display()}, paths...)}
	data := map[string]any{"semantics": contract.Independent, "from_backup": id}
	if len(todo) > 0 {
		now, e := r.saveBackup(ctx, r.head(ctx), todo)
		if e != nil {
			return contract.Fail("Could not save the backup, so nothing was changed", e)
		}
		data["backup"] = s.backupNote(now)
		for n, p := range plan {
			if p.Status != restored {
				continue
			}
			i := inBackup[p.Path]
			if err := putBack(tree, m.Files[i], store, i); err != nil {
				plan[n] = restoreResult{Path: p.Path, Status: restoreFailed,
					ItemError: contract.AsItem(contract.Errorf(contract.PermissionDenied, "could not write %s: %s", p.Path, redact(err.Error())))}
			}
		}
	}
	return finishRestore(res, data, plan, "the backup "+id)
}

// uniquePaths removes the repeated paths and gives each the form that git prints.
func uniquePaths(paths []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, p := range paths {
		if p = filepath.ToSlash(p); !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out
}

// backupNote is what a result says about the backup that the call made.
func (s *service) backupNote(m *backupManifest) map[string]any {
	return map[string]any{
		"id":         m.ID,
		"kept_until": m.Created.Add(s.opts.BackupMaxAge).Format(time.RFC3339),
		"kept": fmt.Sprintf("for %s, while it is one of the %d newest backups of the repository and they total at most %d bytes",
			s.opts.BackupMaxAge, s.opts.BackupKeep, s.opts.BackupMaxBytes),
		"undo": fmt.Sprintf("git_restore_files with backup %s", m.ID),
	}
}

func finishRestore(res contract.Result, data map[string]any, plan []restoreResult, from string) contract.Result {
	done, same := []string{}, 0
	for _, p := range plan {
		switch {
		case p.Status == restored:
			done = append(done, p.Path)
		case p.Status == unchanged:
			same++
		default:
			res.Errors = append(res.Errors, (&contract.Error{Code: p.Code, Message: p.Message}).On(p.Path))
		}
	}
	data["results"], data["restored"] = plan, done
	res.Summary = fmt.Sprintf("Restored %d of %d file(s) from %s", len(done), len(plan), from)
	if same > 0 {
		res.Summary += fmt.Sprintf("; %d had that content already", same)
	}
	res.Data = data
	return res
}

func (s *service) registerRestoreTools() {
	addTool(s, contract.Tool{Name: "git_restore_files", Title: "Restore files", Effect: contract.Additive,
		Description: "Gives files the content that a commit has (default HEAD), in the working tree and in the staging area; use it to discard the changes of some files, and not git checkout, git restore or a stash. " +
			"Before it changes a file it copies what the working tree had to a backup outside the repository, and returns its id: the same tool with backup set to that id undoes the call, and leaves the staging area as it is. " +
			"A backup is temporary: 24 hours and the 20 newest by default. Each path has its own result and a stable status: restored, unchanged, not_in_source (a new file: it is never deleted here), " +
			"staged_differs (unstage it first), conflicted, secret, not_a_file or failed."},
		s.restoreFiles, contract.At("paths", contract.Items(1, 200)), contract.At("backup", contract.Pattern(`^bk_[A-Za-z0-9_]+$`)))
}
