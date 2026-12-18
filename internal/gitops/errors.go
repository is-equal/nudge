package gitops

import (
	"context"
	"regexp"
	"strings"

	"github.com/is-equal/nudge/internal/contract"
)

var credentialsInURL = regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.-]*://)[^/\s]*@`)

// redact hides everything before the last @ of the authority of a URL, because a password may
// itself contain @ or :.
func redact(s string) string {
	return credentialsInURL.ReplaceAllString(s, "${1}***@")
}

// tail keeps the last lines of what git said, short and without credentials.
func tail(out output) string {
	text := strings.TrimSpace(out.stderr)
	if text == "" {
		text = strings.TrimSpace(out.stdout)
	}
	lines := strings.Split(text, "\n")
	if len(lines) > 5 {
		lines = lines[len(lines)-5:]
	}
	return clip(redact(strings.TrimSpace(strings.Join(lines, "\n"))), 1000)
}

func clip(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && s[cut]&0xC0 == 0x80 {
		cut--
	}
	return s[:cut] + "..."
}

type rule struct {
	patterns []string
	build    func(out output) *contract.Error
}

func msg(code contract.Code, text string) func(output) *contract.Error {
	return func(out output) *contract.Error {
		if detail := tail(out); detail != "" {
			return contract.Errorf(code, "%s (git said: %s)", text, detail)
		}
		return contract.Errorf(code, "%s", text)
	}
}

var signingRule = rule{
	[]string{"gpg failed to sign", "agent refused operation", "op-ssh-sign", "failed to sign the data", "Couldn't load public key", "Load key", "incorrect passphrase", "No secret key", "signing failed", "error: Signing", "gpg: signing failed"},
	msg(contract.SignatureAuthorizationRequired, "signing the object failed; approve the signing prompt (for example in 1Password or the key agent) and retry"),
}

// lockRule is a git lock failure: another git process holds index.lock, a ref lock or the config
// lock, or moved the ref between git's read and its write. It never says to delete the lock
// file, because it may belong to a live process.
var lockRule = rule{
	[]string{".lock': File exists", "could not lock config file", "but expected"},
	func(out output) *contract.Error { return lockError(out) },
}

var lockPathInMessage = regexp.MustCompile(`Unable to create '([^']+\.lock)'`)

// lockError reports a lock failure. Every one is retryable: another git process is most likely
// working. The message names the lock file when git did, and says that only the person, never the
// agent, may remove it, and only after checking that no git process is running. The path is looked
// up in all of git's output, because older git versions follow it with more lines than the tail
// keeps.
func lockError(out output) *contract.Error {
	said := tail(out)
	file := "the lock file"
	if m := lockPathInMessage.FindStringSubmatch(redact(out.stderr + "\n" + out.stdout)); m != nil {
		file = m[1]
	}
	return contract.Errorf(contract.ConcurrentModification,
		"another git process is working in this repository (a lock is held or a ref moved); wait a moment and retry. If it keeps failing and no git process is running, the person (not the agent) may remove %s (git said: %s)", file, said)
}

// rules run in order; the first match wins.
var rules = []rule{
	{[]string{"not a git repository"}, msg(contract.RepositoryNotFound, "the path is not a git repository")},
	{[]string{"does not appear to be a git repository"}, msg(contract.ResourceNotFound, "the remote repository does not exist")},
	signingRule,
	{[]string{"Permission denied (publickey", "Authentication failed", "could not read Username", "could not read Password", "terminal prompts disabled", "Repository not found", "Host key verification failed"},
		msg(contract.RemoteAuthenticationFailed, "the remote refused the credentials; check the credential helper or the SSH agent, approve any prompt, then retry")},
	{[]string{"[rejected]", "non-fast-forward", "fetch first", "Updates were rejected", "tip of your current branch is behind"},
		msg(contract.InvalidState, "the remote has commits that the local branch lacks; fetch and integrate them first")},
	{[]string{"Need to specify how to reconcile divergent branches", "Not possible to fast-forward"},
		msg(contract.InvalidState, "the branches diverged; fetch, preview a merge or a rebase, and execute one of them")},
	{[]string{"would be overwritten", "Please commit your changes or stash", "have unstaged changes", "have uncommitted changes", "unmerged paths", "unmerged files", "needs merge", "Cannot merge", "not uptodate", "resolve your current index first"},
		msg(contract.InvalidState, "local changes are in the way; commit or stash them first")},
	{[]string{"not concluded your merge", "middle of", "already a rebase-", "is already in progress", "already in progress"},
		msg(contract.InvalidState, "another operation is in progress; continue or abort it first")},
	{[]string{"nothing to commit", "no changes added to commit", "nothing added to commit", "No changes", "did you forget to use 'git add'", "is now empty"},
		msg(contract.InvalidState, "there is nothing to commit")},
	{[]string{"not fully merged", "Cannot delete branch", "already checked out", "already used by worktree", "contains modified or untracked files", "initial commit yet", "does not have any commits yet", "not currently on a branch", "has no upstream branch", "no tracking information", "Cannot rebase onto multiple branches"},
		msg(contract.InvalidState, "the repository state does not allow this operation")},
	{[]string{"already exists"}, msg(contract.ResourceAlreadyExists, "the target already exists")},
	{[]string{"unknown revision", "bad revision", "not a valid object name", "Needed a single revision", "invalid reference", "did not match any", "not found", "no such path", "does not exist", "is not a commit", "bad object", "ambiguous argument", "not a valid ref", "no such"},
		msg(contract.ResourceNotFound, "a revision, branch or path was not found")},
	{[]string{"CONFLICT (", "Automatic merge failed", "could not apply", "Merge conflict in"},
		msg(contract.GitConflict, "the operation stopped on conflicts")},
}

func isLockFailure(text string) bool {
	for _, p := range lockRule.patterns {
		if strings.Contains(text, p) {
			// "but expected" belongs to a lock failure only for a ref.
			return p != "but expected" || strings.Contains(text, "cannot lock ref")
		}
	}
	return false
}

// classify maps the exit of a failed git command to a stable code. signing tells that the
// repository signs commits, which makes an unexplained write failure a signing failure.
func classify(out output, signing bool) *contract.Error {
	text := out.stderr + "\n" + clip(out.stdout, 4096)
	if isLockFailure(text) {
		return lockRule.build(out)
	}
	if signing && strings.Contains(text, "failed to write commit object") {
		return signingRule.build(out)
	}
	for _, r := range rules {
		for _, p := range r.patterns {
			if strings.Contains(text, p) {
				return r.build(out)
			}
		}
	}
	if detail := tail(out); detail != "" {
		return contract.Errorf(contract.GitCommandFailed, "git failed: %s", detail)
	}
	return contract.Errorf(contract.GitCommandFailed, "git failed with exit code %d", out.code)
}

// fail classifies a failed command. The signing hint costs one config read, so it is read only
// for the one message that needs it.
func (r *repo) fail(ctx context.Context, out output) *contract.Error {
	signing := false
	if strings.Contains(out.stderr, "failed to write commit object") {
		signing = r.signingEnabled(ctx)
	}
	return classify(out, signing)
}

// opFailure classifies a failed merge, rebase, pick or stash apply: conflicts first, then an
// operation that stopped, then the general rules.
func (r *repo) opFailure(ctx context.Context, out output) *contract.Error {
	if files := r.unmerged(ctx); len(files) > 0 {
		return conflictError(files)
	}
	e := r.fail(ctx, out)
	if e.Code != contract.GitCommandFailed {
		return e
	}
	if op := r.inProgress(ctx); op != opNone {
		return contract.Errorf(contract.InvalidState, "the %s stopped and is still in progress; use git_get_status, then git_continue_operation or git_abort_operation (git said: %s)", op, tail(out))
	}
	return e
}

func conflictError(files []string) *contract.Error {
	shown := files
	if len(shown) > 20 {
		shown = shown[:20]
	}
	return contract.Errorf(contract.GitConflict,
		"%d file(s) have conflicts: %s. The operation is left in progress. Next: git_get_conflicts, git_resolve_conflicts, then git_continue_operation, or git_abort_operation to undo it",
		len(files), strings.Join(shown, ", "))
}
