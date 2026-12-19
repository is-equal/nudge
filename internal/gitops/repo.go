package gitops

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/is-equal/nudge/internal/contract"
	"github.com/is-equal/nudge/internal/secretfiles"
)

// repo is a repository whose top level is known to be inside a root.
type repo struct {
	s   *service
	top string
	// env is added to every command of this repo value; the merge preview uses it to write to a
	// temporary object directory.
	env []string
	// common is the real path of the common git directory, which linked worktrees share; it keys
	// the repository lock.
	common string
	// lock is the repository lock that a write call holds, nil in a read-only call.
	lock *repoLock
	// secretRules caches the secret files of nudge.yaml at the top level for this call.
	secretRules *secretfiles.Rules
}

// secrets are the secret files that the nudge.yaml at the top level lists, with the one of the
// main branch, so a checkout of an older commit keeps them; the tools never return their content.
// They are read once per call, so a change takes effect at the next call.
func (r *repo) secrets(ctx context.Context) *secretfiles.Rules {
	if r.secretRules != nil {
		return r.secretRules
	}
	var lists []*secretfiles.Rules
	if root, err := os.OpenRoot(r.top); err == nil {
		lists = append(lists, secretfiles.Load(root.FS()))
		root.Close()
	}
	for _, ref := range secretfiles.MainRefs {
		out, err := r.try(ctx, spec{args: []string{"cat-file", "blob", ref + ":" + secretfiles.ConfigFile}, readOnly: true})
		if err == nil && !out.failed() {
			lists = append(lists, secretfiles.Parse([]byte(out.stdout)))
		}
	}
	r.secretRules = secretfiles.Combine(lists...)
	return r.secretRules
}

// secretRefusal is the answer to a call that would return the content of a secret file.
func (r *repo) secretRefusal(ctx context.Context, path string) *contract.Error {
	if err := r.secrets(ctx).Err(); err != nil {
		return contract.Errorf(contract.PathNotAllowed, "%s cannot be used (%v), so every file counts as secret; fix it", secretfiles.ConfigFile, err).On(path)
	}
	return contract.Errorf(contract.PathNotAllowed, "the file is a secret file of the project (secret_files in %s), so its content is not returned", secretfiles.ConfigFile).On(path)
}

// markSecrets marks each change whose path, or old path, is a secret file, and returns those paths
// for a patch to leave out.
func (r *repo) markSecrets(ctx context.Context, changes []fileChange) []string {
	rules := r.secrets(ctx)
	if rules.None() {
		return nil
	}
	var out []string
	for i := range changes {
		c := &changes[i]
		if rules.Match(c.Path) || (c.OldPath != "" && rules.Match(c.OldPath)) {
			c.Protected = true
			out = append(out, c.Path)
			if c.OldPath != "" {
				out = append(out, c.OldPath)
			}
		}
	}
	return out
}

func secretsLeftOut(n int) string {
	return fmt.Sprintf("%d secret file(s) of %s were left out of the patch", n, secretfiles.ConfigFile)
}

// openRepo resolves the repo argument. The directory must be inside a root even after symlinks,
// and so must the top level that git reports, because a repository may sit in a parent
// directory outside every root. The git directory must be the top level's own .git, or the .git
// of the main work tree for a linked worktree. A plain directory that only looks like a git
// directory, such as a planted one in a clone, is never used, because its config could run code.
func (s *service) openRepo(ctx context.Context, arg string) (*repo, *contract.Error) {
	dir, err := s.srv.Roots.ResolveExisting(arg)
	if err != nil {
		return nil, err
	}
	// core.fsmonitor=false is only a second line of defense for discovery; the first is
	// safe.bareRepository=explicit, which every command carries.
	out, gitErr := s.try(ctx, dir, spec{args: []string{"rev-parse", "--path-format=absolute", "--show-toplevel", "--absolute-git-dir", "--git-common-dir"}, readOnly: true,
		config: [][2]string{{"core.fsmonitor", "false"}}})
	if gitErr != nil {
		return nil, gitErr
	}
	lines := strings.Split(strings.TrimSpace(out.stdout), "\n")
	if out.failed() || len(lines) < 3 || lines[0] == "" {
		return nil, contract.Errorf(contract.RepositoryNotFound, "%s is not inside a git work tree", s.srv.Roots.Display(dir, "")).On(arg)
	}
	top := filepath.Clean(lines[0])
	if _, _, e := s.srv.Roots.Resolve(top); e != nil {
		return nil, contract.Errorf(contract.PathNotAllowed, "the repository top level is outside the allowed roots").On(arg)
	}
	if !s.genuineGitDir(top, lines[1], lines[2]) {
		return nil, contract.Errorf(contract.RepositoryNotFound, "%s is not a repository: its git directory is not the .git of its work tree", s.srv.Roots.Display(dir, "")).On(arg)
	}
	common := lines[2]
	if !filepath.IsAbs(common) {
		common = filepath.Join(top, common)
	}
	return &repo{s: s, top: top, common: realOrClean(common)}, nil
}

// genuineGitDir accepts three layouts, each tied to a real repository inside a root:
//   - <top>/.git, a directory;
//   - a linked worktree: <top>/.git is a gitfile and the git dir is <common>/worktrees/<name>,
//     where common is itself a genuine git dir;
//   - a submodule: <top>/.git is a gitfile and the git dir sits in the modules directory of a
//     genuine git dir (the superproject's .git/modules/<name>, nested ones included).
//
// A gitfile to any other directory is refused, because a lookalike there could carry a config
// that runs code.
func (s *service) genuineGitDir(top, gitDir, common string) bool {
	gitDir = realOrClean(gitDir)
	own := realOrClean(filepath.Join(top, ".git"))
	if gitDir == own {
		return true
	}
	if info, err := os.Lstat(filepath.Join(top, ".git")); err != nil || !info.Mode().IsRegular() {
		return false
	}
	if !filepath.IsAbs(common) {
		common = filepath.Join(top, common)
	}
	common = realOrClean(common)
	if gitDir == common {
		return s.inModules(gitDir) || s.separateGitDir(top, gitDir)
	}
	return filepath.Dir(gitDir) == filepath.Join(common, "worktrees") && (s.genuineBase(common) || s.separateGitDir(top, common))
}

// separateGitDir accepts a repository made with --separate-git-dir: <top>/.git is a gitfile whose
// target is the git directory, inside or outside the roots. Only a person or git itself writes
// such a gitfile: a clone cannot commit a .git entry and filesystem-mcp refuses to write one. For
// a linked worktree of it, top is the worktree and the gitfile points into dir/worktrees, so the
// target is matched against dir or one of its worktrees.
func (s *service) separateGitDir(top, dir string) bool {
	if !contract.LooksLikeGitDir(dir) {
		return false
	}
	data, err := os.ReadFile(filepath.Join(top, ".git"))
	if err != nil || len(data) > 4096 {
		return false
	}
	target, found := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir:")
	if !found {
		return false
	}
	target = strings.TrimSpace(target)
	if !filepath.IsAbs(target) {
		target = filepath.Join(top, target)
	}
	target = realOrClean(target)
	return target == dir || filepath.Dir(target) == filepath.Join(dir, "worktrees")
}

// genuineBase tells that dir is a git dir that a real repository owns: a .git directory inside a
// root, a submodule's git dir, or a linked worktree's git dir of either.
func (s *service) genuineBase(dir string) bool {
	if filepath.Base(dir) == ".git" {
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() || !contract.LooksLikeGitDir(dir) {
			return false
		}
		_, _, e := s.srv.Roots.Resolve(dir)
		return e == nil
	}
	if parent := filepath.Dir(dir); filepath.Base(parent) == "worktrees" {
		return s.genuineBase(filepath.Dir(parent))
	}
	return s.inModules(dir)
}

// inModules tells that dir lies under a "modules" directory whose owner is genuine. The name of
// a submodule may hold slashes and even "modules", so each "modules" ancestor is tried.
func (s *service) inModules(dir string) bool {
	if !contract.LooksLikeGitDir(dir) {
		return false
	}
	for p := filepath.Dir(dir); p != filepath.Dir(p); p = filepath.Dir(p) {
		if filepath.Base(p) == "modules" && s.genuineBase(filepath.Dir(p)) {
			return true
		}
	}
	return false
}

func realOrClean(p string) string {
	if real, err := filepath.EvalSymlinks(p); err == nil {
		return real
	}
	return filepath.Clean(p)
}

func (r *repo) display() string {
	return r.s.display(r.top)
}

// display shows an absolute path the way the agent can pass it back.
func (s *service) display(abs string) string {
	rootDir, rel, err := s.srv.Roots.Resolve(abs)
	if err != nil {
		return abs
	}
	return s.srv.Roots.Display(rootDir, rel)
}

// head returns the commit of HEAD, or "" for a repository without commits.
func (r *repo) head(ctx context.Context) string {
	out, err := r.try(ctx, spec{args: []string{"rev-parse", "--verify", "--quiet", "HEAD^{commit}"}, readOnly: true})
	if err != nil || out.failed() {
		return ""
	}
	return strings.TrimSpace(out.stdout)
}

func (r *repo) currentBranch(ctx context.Context) string {
	out, err := r.try(ctx, spec{args: []string{"branch", "--show-current"}, readOnly: true})
	if err != nil || out.failed() {
		return ""
	}
	return strings.TrimSpace(out.stdout)
}

// commitOf resolves a validated revision to a commit sha.
func (r *repo) commitOf(ctx context.Context, rev string) (string, *contract.Error) {
	if e := checkRevision(rev); e != nil {
		return "", e
	}
	out, err := r.try(ctx, spec{args: []string{"rev-parse", "--verify", "--quiet", "--end-of-options", rev + "^{commit}"}, readOnly: true})
	if err != nil {
		return "", err
	}
	sha := strings.TrimSpace(out.stdout)
	if out.failed() || sha == "" {
		return "", contract.Errorf(contract.ResourceNotFound, "revision %q does not name a commit", rev).On(rev)
	}
	return sha, nil
}

type operation string

const (
	opNone       operation = "none"
	opMerge      operation = "merge"
	opRebase     operation = "rebase"
	opCherryPick operation = "cherry_pick"
	opRevert     operation = "revert"
	opBisect     operation = "bisect"
)

var markers = []struct {
	file string
	op   operation
}{
	{"rebase-merge", opRebase},
	{"rebase-apply", opRebase},
	{"MERGE_HEAD", opMerge},
	{"CHERRY_PICK_HEAD", opCherryPick},
	{"REVERT_HEAD", opRevert},
	{"BISECT_LOG", opBisect},
}

// inProgress tells which operation the repository is in the middle of.
func (r *repo) inProgress(ctx context.Context) operation {
	args := []string{"rev-parse", "--path-format=absolute"}
	for _, m := range markers {
		args = append(args, "--git-path", m.file)
	}
	out, err := r.try(ctx, spec{args: args, readOnly: true})
	if err != nil || out.failed() {
		return opNone
	}
	lines := strings.Split(strings.TrimSpace(out.stdout), "\n")
	for i, m := range markers {
		if i >= len(lines) {
			break
		}
		if exists(lines[i]) {
			return m.op
		}
	}
	return opNone
}

// unmerged lists the paths with conflicts.
func (r *repo) unmerged(ctx context.Context) []string {
	out, err := r.try(ctx, spec{args: []string{"diff", "--name-only", "--diff-filter=U", "-z"}, readOnly: true})
	if err != nil || out.failed() {
		return nil
	}
	return splitNul(out.stdout)
}

// remotes lists the names of the remotes.
func (r *repo) remotes(ctx context.Context) ([]string, *contract.Error) {
	out, err := r.read(ctx, "remote")
	if err != nil {
		return nil, err
	}
	return nonEmptyLines(out.stdout), nil
}

func (r *repo) signingEnabled(ctx context.Context) bool {
	out, err := r.try(ctx, spec{args: []string{"config", "--type=bool", "--get", "commit.gpgsign"}, readOnly: true})
	return err == nil && strings.TrimSpace(out.stdout) == "true"
}

// requireNoOperation refuses to start a new operation on top of one that is in progress.
func (r *repo) requireNoOperation(ctx context.Context) *contract.Error {
	if op := r.inProgress(ctx); op != opNone {
		return contract.Errorf(contract.InvalidState, "a %s is in progress; continue or abort it first", op)
	}
	return nil
}

// requireHead refuses a stale expectation, because another process changed the branch.
func (r *repo) requireHead(ctx context.Context, expected string) *contract.Error {
	if expected == "" {
		return nil
	}
	if current := r.head(ctx); current != expected {
		return contract.Errorf(contract.ConcurrentModification, "HEAD is now %s, not the expected %s; read the state again", shortSHA(current), shortSHA(expected))
	}
	return nil
}

func shortSHA(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}
