package gitops_test

import (
	"strings"
	"testing"

	"github.com/is-equal/nudge/mcp/internal/contract"
)

// cloneOf returns a second clone of the bare remote, where "another person" works.
func cloneOf(t *testing.T, bare string) string {
	t.Helper()
	dir := realPath(t, t.TempDir())
	git(t, dir, "clone", "-q", bare, "other")
	return dir + "/other"
}

func TestFetchReportsTheRefsThatMoved(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	bare := withRemote(t, dir)
	other := cloneOf(t, bare)
	commitFile(t, other, "n.txt", "n", "feat: n")
	git(t, other, "push", "-q", "origin", "main")
	r := ok(t, connect(t, dir), "git_fetch", args{})
	var d struct {
		Updated []struct{ Status, Ref string }
	}
	r.DataInto(t, &d)
	if len(d.Updated) != 1 || d.Updated[0].Status != "fast_forward" || !strings.Contains(d.Updated[0].Ref, "origin/main") {
		t.Fatalf("unexpected update list: %+v", d.Updated)
	}
}

func TestFetchWithSeveralRemotesAsksWhichOneUnlessAllIsSet(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	withRemote(t, dir)
	second := realPath(t, t.TempDir())
	git(t, second, "init", "-q", "--bare")
	git(t, dir, "remote", "add", "backup", second)
	c := connect(t, dir)
	wantCode(t, c.Call("git_fetch", args{}), contract.AmbiguousTarget)
	ok(t, c, "git_fetch", args{"all": true})
	ok(t, c, "git_fetch", args{"remote": "origin"})
	wantCode(t, c.Call("git_fetch", args{"remote": "nope"}), contract.ResourceNotFound)
}

func TestPullFastForwardsToTheRemoteCommit(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	bare := withRemote(t, dir)
	other := cloneOf(t, bare)
	want := commitFile(t, other, "n.txt", "n", "feat: n")
	git(t, other, "push", "-q", "origin", "main")
	r := ok(t, connect(t, dir), "git_pull", args{})
	if git(t, dir, "rev-parse", "HEAD") != want || !field[bool](t, r, "changed") {
		t.Fatalf("pull did not fast-forward: %s", r.Data)
	}
}

func TestPullOfDivergedBranchesWithoutConfigExplainsTheOptions(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	bare := withRemote(t, dir)
	other := cloneOf(t, bare)
	commitFile(t, other, "n.txt", "n", "feat: n")
	git(t, other, "push", "-q", "origin", "main")
	commitFile(t, dir, "m.txt", "m", "feat: m")
	r := connect(t, dir).Call("git_pull", args{})
	wantCode(t, r, contract.InvalidState)
	if !strings.Contains(r.Errors[0].Message, "git_preview_merge") {
		t.Fatalf("the message must name the next tools: %s", r.Errors[0].Message)
	}
}

func TestPushSendsTheBranchAndSetsTheUpstream(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	bare := withRemote(t, dir)
	git(t, dir, "switch", "-q", "-c", "topic")
	want := commitFile(t, dir, "t.txt", "t", "feat: t")
	ok(t, connect(t, dir), "git_push", args{"set_upstream": true})
	if git(t, bare, "rev-parse", "topic") != want || git(t, dir, "config", "branch.topic.remote") != "origin" {
		t.Fatal("the branch must reach the remote and track it")
	}
}

func TestPushRejectedAsNonFastForwardIsAnInvalidStateWithAdvice(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	bare := withRemote(t, dir)
	other := cloneOf(t, bare)
	commitFile(t, other, "n.txt", "n", "feat: n")
	git(t, other, "push", "-q", "origin", "main")
	commitFile(t, dir, "m.txt", "m", "feat: m")
	r := connect(t, dir).Call("git_push", args{})
	wantCode(t, r, contract.InvalidState)
	if !strings.Contains(r.Errors[0].Message, "fetch and integrate") {
		t.Fatalf("want advice: %s", r.Errors[0].Message)
	}
}

func TestForcePushWithLeaseIsGatedByTheServerFlag(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	bare := withRemote(t, dir)
	git(t, dir, "commit", "-q", "--amend", "-m", "feat: rewritten")
	wantCode(t, connect(t, dir).Call("git_push", args{"force_with_lease": true}), contract.AuthorizationRequired)
	wantCode(t, connect(t, dir).Call("git_push", args{}), contract.InvalidState)
	ok(t, destructive(t, dir), "git_push", args{"force_with_lease": true})
	if git(t, bare, "rev-parse", "main") != git(t, dir, "rev-parse", "HEAD") {
		t.Fatal("the remote must have the rewritten commit")
	}
}

func TestPushWithSeveralRemotesAndNoUpstreamAsksWhichOne(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	for _, name := range []string{"a", "b"} {
		bare := realPath(t, t.TempDir())
		git(t, bare, "init", "-q", "--bare")
		git(t, dir, "remote", "add", name, bare)
	}
	wantCode(t, connect(t, dir).Call("git_push", args{}), contract.AmbiguousTarget)
}
