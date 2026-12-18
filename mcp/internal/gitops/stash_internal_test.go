package gitops

import (
	"bytes"
	"context"
	"os/exec"
	"strings"
	"testing"

	"github.com/is-equal/nudge/mcp/internal/contract"
	"github.com/is-equal/nudge/mcp/internal/mcptest"
)

// A stash pushed between the lookup of a stash and its drop moves every index by one. The drop
// must follow the sha, not the index.
func TestStashRefFollowsTheShaWhenAnotherStashIsPushed(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) string {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	git("commit", "-q", "--allow-empty", "-m", "init")
	if err := exec.Command("sh", "-c", "echo a > "+dir+"/f").Run(); err != nil {
		t.Fatal(err)
	}
	git("add", "f")
	git("commit", "-q", "-m", "f")
	srv, err := contract.NewServer(mcptest.Config("git-mcp", dir), "test", &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	r := &repo{s: &service{srv: srv}, top: dir}
	ctx := context.Background()

	exec.Command("sh", "-c", "echo 1 > "+dir+"/f").Run()
	git("stash", "push", "-q")
	target := git("rev-parse", "stash@{0}")
	exec.Command("sh", "-c", "echo 2 > "+dir+"/f").Run()
	git("stash", "push", "-q") // another process pushes: target is now stash@{1}
	ref, found := r.stashRefOf(ctx, target)
	if !found || ref != "stash@{1}" {
		t.Fatalf("ref = %q found=%v, want stash@{1}", ref, found)
	}
	git("stash", "drop", "-q", "stash@{1}")
	if _, found := r.stashRefOf(ctx, target); found {
		t.Fatal("a dropped stash must not be found")
	}
}
