package gitops_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/is-equal/nudge/mcp/internal/contract"
)

// A pre-commit hook must run as in the terminal: git exports GIT_LITERAL_PATHSPECS to hooks when
// it is set, so the server must not set it. Without it the guard of '*.secret' works with paths.
func TestAHookThatGuardsAGlobBlocksACommitWithPathsToo(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	hook(t, dir, "pre-commit", `if git diff --cached --name-only -- '*.secret' | grep -q .; then echo "secret staged" >&2; exit 1; fi
`)
	write(t, dir, "k.secret", "token\n")
	c := connect(t, dir)
	ok(t, c, "git_stage_files", args{"paths": []string{"k.secret"}})
	wantCode(t, c.Call("git_create_commit", args{"message": "feat: k"}), contract.GitCommandFailed)
	ok(t, c, "git_unstage_files", args{"paths": []string{"k.secret"}})
	wantCode(t, c.Call("git_create_commit", args{"message": "feat: k", "paths": []string{"k.secret"}}), contract.GitCommandFailed)
	if strings.Contains(git(t, dir, "ls-tree", "--name-only", "HEAD"), "k.secret") {
		t.Fatal("the hook was bypassed")
	}
}

func TestAHookDoesNotSeeLiteralPathspecsInItsEnvironment(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	out := filepath.Join(t.TempDir(), "env")
	hook(t, dir, "pre-commit", "echo \"[$GIT_LITERAL_PATHSPECS]\" > "+out+"\n")
	write(t, dir, "x.txt", "x\n")
	ok(t, connect(t, dir), "git_create_commit", args{"message": "feat: x", "paths": []string{"x.txt"}})
	if got := strings.TrimSpace(readFile(t, out)); got != "[]" {
		t.Fatalf("hook saw GIT_LITERAL_PATHSPECS=%s", got)
	}
}

func TestPathspecMagicGlobsAndDashesAreLiteralInEveryToolThatTakesPaths(t *testing.T) {
	t.Parallel()
	for _, p := range []string{"*.txt", ":(top)b.txt", ":(glob)*.txt", "-b.txt", "--all", ":!a.txt"} {
		dir := seededRepo(t)
		write(t, dir, "b.txt", "b\n")
		write(t, dir, "a.txt", "changed\n")
		c := connect(t, dir)
		before := git(t, dir, "rev-parse", "HEAD")
		wantCode(t, c.Call("git_create_commit", args{"message": "feat: m", "paths": []string{p}}), contract.ResourceNotFound)
		if git(t, dir, "rev-parse", "HEAD") != before {
			t.Errorf("%q: the commit moved HEAD", p)
		}
		r := c.Call("git_stage_files", args{"paths": []string{p}})
		if r.Success || git(t, dir, "diff", "--cached", "--name-only") != "" {
			t.Errorf("%q: stage must fail and stage nothing", p)
		}
		r = c.Call("git_save_stash", args{"paths": []string{p}})
		if r.Success || git(t, dir, "stash", "list") != "" {
			t.Errorf("%q: stash must fail and stash nothing", p)
		}
	}
	// A file whose name has glob characters is matched literally, and alone.
	dir := seededRepo(t)
	write(t, dir, "*.txt", "star\n")
	write(t, dir, "b.txt", "b\n")
	ok(t, connect(t, dir), "git_create_commit", args{"message": "feat: star", "paths": []string{"*.txt"}})
	if got := git(t, dir, "show", "--name-only", "--format=", "HEAD"); got != "*.txt" {
		t.Fatalf("commit has %q, want only the file named *.txt", got)
	}
	// And "." still means the whole repository.
	ok(t, connect(t, dir), "git_create_commit", args{"message": "feat: rest", "paths": []string{"."}})
	if git(t, dir, "status", "--short") != "" {
		t.Fatal(". must commit everything")
	}
}

func TestACommitOfANewFolderLargerThanTheOutputCapCommitsEveryFile(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	for i := 0; i < 300; i++ {
		write(t, dir, "v/"+strings.Repeat("n", 58)+pad3(i), "x\n")
	}
	ok(t, smallResponses(t, dir), "git_create_commit", args{"message": "feat: v", "paths": []string{"v"}})
	if got := len(strings.Fields(git(t, dir, "ls-tree", "-r", "--name-only", "HEAD", "v"))); got != 300 {
		t.Fatalf("HEAD has %d of the 300 files", got)
	}
	if git(t, dir, "status", "--short") != "" {
		t.Fatal("nothing may be left")
	}
}

func pad3(i int) string { s := "00" + itoa(i); return s[len(s)-3:] }

func itoa(i int) string { b, _ := json.Marshal(i); return string(b) }

func TestAFailedCommitWithADeletedPathLeavesTheDeletionUnstaged(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	hook(t, dir, "pre-commit", "exit 1\n")
	if err := os.Remove(filepath.Join(dir, "a.txt")); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "new.txt", "n\n")
	before := git(t, dir, "ls-files", "--stage")
	wantCode(t, connect(t, dir).Call("git_create_commit", args{"message": "feat: x", "paths": []string{"a.txt", "new.txt"}}), contract.GitCommandFailed)
	if after := git(t, dir, "ls-files", "--stage"); after != before {
		t.Fatalf("index changed:\nbefore %s\nafter  %s", before, after)
	}
	if got := git(t, dir, "status", "--short"); got != "D a.txt\n?? new.txt" && got != " D a.txt\n?? new.txt" {
		t.Fatalf("status = %q", got)
	}
}

func TestATimeoutReportsUnknownWhenAnotherProcessMovedHead(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	marker := filepath.Join(t.TempDir(), "in-hook")
	hook(t, dir, "pre-commit", "touch "+marker+"\nsleep 30\n")
	write(t, dir, "x.txt", "x\n")
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 200 && !fileExists(marker); i++ {
			time.Sleep(10 * time.Millisecond)
		}
		tree := git(t, dir, "rev-parse", "HEAD^{tree}")
		c := git(t, dir, "commit-tree", tree, "-p", "HEAD", "-m", "person")
		git(t, dir, "update-ref", "HEAD", c)
	}()
	r := shortTimeout(t, dir, time.Second).Call("git_create_commit", args{"message": "feat: x", "paths": []string{"x.txt"}})
	<-done
	wantCode(t, r, contract.OperationTimeout)
	var d struct {
		CommitCreated any    `json:"commit_created"`
		SHA           string `json:"sha"`
	}
	if err := json.Unmarshal(r.Data, &d); err != nil {
		t.Fatal(err)
	}
	head := git(t, dir, "rev-parse", "HEAD")
	if d.CommitCreated != "unknown" || d.SHA != head || !strings.Contains(r.Errors[0].Message, "git_get_log") {
		t.Fatalf("data = %s, message = %q", r.Data, r.Errors[0].Message)
	}
	if strings.Contains(git(t, dir, "ls-tree", "--name-only", "HEAD"), "x.txt") {
		t.Fatal("x.txt was never committed")
	}
}

func TestAnAmendThatTimesOutAfterTheRefUpdateReportsTheAmend(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	old := git(t, dir, "rev-parse", "HEAD")
	hook(t, dir, "post-commit", "sleep 5\n")
	r := shortTimeout(t, dir, 1500*time.Millisecond).Call("git_amend_commit", args{"message": "feat: amended", "expected_head": old})
	wantCode(t, r, contract.OperationTimeout)
	head := git(t, dir, "rev-parse", "HEAD")
	if head == old {
		t.Fatal("the amend must exist: the hook runs after the ref update")
	}
	var d struct {
		Amended any    `json:"amended"`
		SHA     string `json:"sha"`
	}
	if err := json.Unmarshal(r.Data, &d); err != nil || d.Amended != true || d.SHA != head || !strings.Contains(r.Errors[0].Message, head) {
		t.Fatalf("data = %s, message = %q", r.Data, r.Errors[0].Message)
	}
}

func TestTheCleanupAlsoRemovesTheIntentToAddOfAFileRemovedDuringTheCommit(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	hook(t, dir, "pre-commit", "rm -f x.txt\nexit 1\n")
	write(t, dir, "x.txt", "x\n")
	wantCode(t, connect(t, dir).Call("git_create_commit", args{"message": "feat: x", "paths": []string{"x.txt"}}), contract.GitCommandFailed)
	if got := git(t, dir, "ls-files", "--stage"); strings.Contains(got, "x.txt") {
		t.Fatalf("leftover index entry %q", got)
	}
}

func TestTheCleanupKeepsAnIntentToAddThatThePersonHadBeforeTheCall(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	hook(t, dir, "pre-commit", "exit 1\n")
	write(t, dir, "mine.txt", "m\n")
	git(t, dir, "add", "-N", "mine.txt")
	write(t, dir, "x.txt", "x\n")
	wantCode(t, connect(t, dir).Call("git_create_commit", args{"message": "feat: x", "paths": []string{"mine.txt", "x.txt"}}), contract.GitCommandFailed)
	if got := git(t, dir, "ls-files", "--stage"); !strings.Contains(got, "mine.txt") || strings.Contains(got, "x.txt") {
		t.Fatalf("index = %q, want the person's mine.txt kept and x.txt gone", got)
	}
}

// Known limit, documented in docs/git-mcp.md: git has no single command that removes an
// intent-to-add entry only if it still is one, so the cleanup reads the entries and removes them
// with a second command. A git add in that window is lost. The window is two git processes long.
func TestTheCleanupRemovesContentThePersonStagedBetweenItsTwoCommands(t *testing.T) {
	t.Skip("known limit: git offers no atomic remove-if-still-intent-to-add; see docs/git-mcp.md")
	dir := seededRepo(t)
	hook(t, dir, "pre-commit", "exit 1\n")
	write(t, dir, "x.txt", "agent\n")
	wrapGit(t, `[ "$1" = update-index ]`, `unset GIT_INDEX_FILE GIT_CONFIG_COUNT; cd `+dir+` && echo person > x.txt && $REAL add x.txt`)
	wantCode(t, connect(t, dir).Call("git_create_commit", args{"message": "feat: x", "paths": []string{"x.txt"}}), contract.GitCommandFailed)
	if got := git(t, dir, "ls-files", "--stage", "x.txt"); got == "" {
		t.Fatal("the person's staged x.txt was removed by the cleanup")
	}
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
