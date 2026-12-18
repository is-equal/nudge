package gitops

import (
	"strings"
	"testing"

	"github.com/is-equal/nudge/internal/contract"
)

func TestGitFailuresMapToStableCodes(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		stderr  string
		stdout  string
		signing bool
		want    contract.Code
	}{
		{"a signing program that fails", "error: gpg failed to sign the data\nfatal: failed to write commit object", "", false, contract.SignatureAuthorizationRequired},
		{"a key agent that refuses", "agent refused operation", "", false, contract.SignatureAuthorizationRequired},
		{"an unexplained write failure while signing is on", "fatal: failed to write commit object", "", true, contract.SignatureAuthorizationRequired},
		{"the same write failure without signing", "fatal: failed to write commit object", "", false, contract.GitCommandFailed},
		{"a refused ssh key", "git@github.com: Permission denied (publickey).\nfatal: Could not read from remote repository.", "", false, contract.RemoteAuthenticationFailed},
		{"a missing username without a prompt", "fatal: could not read Username for 'https://github.com': terminal prompts disabled", "", false, contract.RemoteAuthenticationFailed},
		{"a remote that hides a private repository", "ERROR: Repository not found.\nfatal: Could not read from remote repository.", "", false, contract.RemoteAuthenticationFailed},
		{"a remote path that does not exist", "fatal: '/nope' does not appear to be a git repository\nfatal: Could not read from remote repository.", "", false, contract.ResourceNotFound},
		{"a rejected push", " ! [rejected]        main -> main (fetch first)\nerror: failed to push some refs", "", false, contract.InvalidState},
		{"a push that a hook declines", " ! [remote rejected] main -> main (pre-receive hook declined)\nerror: failed to push some refs", "", false, contract.GitCommandFailed},
		{"local changes in the way", "error: Your local changes to the following files would be overwritten by checkout:\n\ta.txt", "", false, contract.InvalidState},
		{"nothing to commit", "", "On branch main\nnothing to commit, working tree clean", false, contract.InvalidState},
		{"an unknown revision", "fatal: ambiguous argument 'zzz': unknown revision or path not in the working tree.", "", false, contract.ResourceNotFound},
		{"a branch that exists", "fatal: a branch named 'x' already exists", "", false, contract.ResourceAlreadyExists},
		{"a merge conflict", "", "CONFLICT (content): Merge conflict in a.txt\nAutomatic merge failed", false, contract.GitConflict},
		{"anything else", "fatal: something odd", "", false, contract.GitCommandFailed},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := classify(output{stderr: c.stderr, stdout: c.stdout, code: 1}, c.signing)
			if got.Code != c.want {
				t.Fatalf("want %s, got %s: %s", c.want, got.Code, got.Message)
			}
		})
	}
}

func TestSigningAndAuthenticationFailuresAreRetryableAndAskForTheUser(t *testing.T) {
	t.Parallel()
	for _, stderr := range []string{"gpg failed to sign the data", "Permission denied (publickey)"} {
		e := classify(output{stderr: stderr, code: 1}, false)
		if !e.Retryable || !e.UserAction {
			t.Errorf("%q: want retryable with a user action, got %+v", stderr, e)
		}
	}
}

func TestErrorMessagesHideCredentialsAndStayShort(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("x", 3000)
	e := classify(output{stderr: "fatal: unable to access 'https://user:s3cret@example.com/r.git/': " + long, code: 128}, false)
	if strings.Contains(e.Message, "s3cret") || len(e.Message) > 1200 {
		t.Fatalf("message leaks or is long (%d bytes): %.200s", len(e.Message), e.Message)
	}
}

// git 2.47 follows the path with six lines, more than the tail keeps.
func TestTheLockErrorNamesTheFileWhenGitSaysMoreThanTheTailKeeps(t *testing.T) {
	stderr := "fatal: Unable to create '/repo/.git/index.lock': File exists.\n\n" +
		"Another git process seems to be running in this repository, e.g.\n" +
		"an editor opened by 'git commit'. Please make sure all processes\n" +
		"are terminated then try again. If it still fails, a git process\n" +
		"may have crashed in this repository earlier:\n" +
		"remove the file manually to continue."
	e := lockError(output{stderr: stderr})
	if !strings.Contains(e.Message, "may remove /repo/.git/index.lock") {
		t.Fatalf("message = %q", e.Message)
	}
}
