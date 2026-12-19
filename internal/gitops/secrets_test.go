package gitops_test

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/is-equal/nudge/internal/contract"
)

// oldCheckout makes the case of a checkout of an old commit: the main branch protects
// config/creds.txt in its nudge.yaml, but the commits before that had the secret, and the work
// tree is now at the first of them, where no nudge.yaml exists.
func oldCheckout(t *testing.T) (dir, first, second string) {
	t.Helper()
	dir = seededRepo(t)
	first = commitFile(t, dir, "config/creds.txt", "PASSWORD=s3cr3t-one\n", "feat: add creds")
	second = commitFile(t, dir, "config/creds.txt", "PASSWORD=s3cr3t-two\n", "fix: rotate creds")
	commitFile(t, dir, "nudge.yaml", "secret_files:\n  - config/creds.txt\n", "chore: protect creds")
	git(t, dir, "checkout", "-q", "--detach", first)
	return dir, first, second
}

func noSecret(t *testing.T, what string, data []byte) {
	t.Helper()
	if strings.Contains(string(data), "s3cr3t") {
		t.Errorf("%s: the secret is in the answer: %s", what, data)
	}
}

func TestAnOldCommitWithoutNudgeYAMLStillHidesTheSecretsOfTheMainBranch(t *testing.T) {
	t.Parallel()
	dir, first, second := oldCheckout(t)
	write(t, dir, "config/creds.txt", "PASSWORD=s3cr3t-local\n")
	write(t, dir, "a.txt", "one\nTWO\nthree\n")
	c := connect(t, dir)

	r := ok(t, c, "git_show_commits", args{"revisions": []string{first, second}, "detail": "patch"})
	noSecret(t, "show", r.Data)
	if !strings.Contains(string(r.Data), `"path":"config/creds.txt"`) || !strings.Contains(string(r.Data), `"protected":true`) {
		t.Errorf("show lists the secret file by name, marked protected: %s", r.Data)
	}

	for _, a := range []args{
		{"scope": "commits", "from": first, "to": second, "detail": "patch"},
		{"scope": "commits", "from": first + "~1", "to": second, "detail": "patch"},
		{"scope": "unstaged", "detail": "patch"},
		{"scope": "all_uncommitted", "detail": "patch"},
	} {
		r := ok(t, c, "git_get_diff", a)
		noSecret(t, "diff", r.Data)
		if !strings.Contains(strings.Join(r.Warnings, " "), "secret file") {
			t.Errorf("diff %v: want a warning that the secret file was left out: %v", a, r.Warnings)
		}
	}
	if r := ok(t, c, "git_get_diff", args{"scope": "unstaged", "detail": "patch"}); !strings.Contains(string(r.Data), "+TWO") {
		t.Errorf("the other files keep their patch: %s", r.Data)
	}

	r = c.Call("git_get_blame", args{"path": "config/creds.txt", "include_text": true})
	noSecret(t, "blame", r.Data)
	wantCode(t, r, contract.PathNotAllowed)
	ok(t, c, "git_get_blame", args{"path": "config/creds.txt"})
}

func TestARenamedSecretIsLeftOutOfThePatchOnBothSides(t *testing.T) {
	t.Parallel()
	dir, _, _ := oldCheckout(t)
	git(t, dir, "mv", "config/creds.txt", "notes.txt")
	write(t, dir, "notes.txt", "PASSWORD=s3cr3t-one\nUSER=s3cr3t-user\n")
	git(t, dir, "commit", "-q", "-am", "chore: move")
	r := ok(t, connect(t, dir), "git_show_commits", args{"revisions": []string{"HEAD"}, "detail": "patch"})
	noSecret(t, "show of a rename", r.Data)
}

func TestTheConflictBlocksOfASecretFileAreNotReturned(t *testing.T) {
	t.Parallel()
	dir, _, second := oldCheckout(t)
	commitFile(t, dir, "config/creds.txt", "PASSWORD=s3cr3t-mine\n", "fix: local creds")
	pick := exec.Command("git", "cherry-pick", second)
	pick.Dir = dir
	if pick.Run() == nil {
		t.Fatal("want a conflict")
	}
	r := ok(t, connect(t, dir), "git_get_conflicts", args{"include_content": true})
	noSecret(t, "conflicts", r.Data)
	if !strings.Contains(string(r.Data), `"protected":true`) {
		t.Errorf("want the file marked protected: %s", r.Data)
	}
}

func TestWithoutAnyNudgeYAMLThePatchIsWhole(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	write(t, dir, "a.txt", "one\nTWO\nthree\n")
	r := ok(t, connect(t, dir), "git_get_diff", args{"scope": "unstaged", "detail": "patch"})
	if !strings.Contains(string(r.Data), "+TWO") || len(r.Warnings) != 0 {
		t.Errorf("want the whole patch and no warning: %s %v", r.Data, r.Warnings)
	}
}
