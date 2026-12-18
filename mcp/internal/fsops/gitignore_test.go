package fsops_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/is-equal/nudge/mcp/internal/contract"
	"github.com/is-equal/nudge/mcp/internal/fsops"
)

func needGit(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
}

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

// repoEnv makes a git work tree and a server whose root is its sub folder (or the top).
func repoEnv(t *testing.T, sub string) (*env, string) {
	t.Helper()
	return repoEnvWith(t, sub)
}

func repoEnvWith(t *testing.T, sub string, tweaks ...func(*setup)) (*env, string) {
	t.Helper()
	needGit(t)
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	gitIn(t, top, "init", "-q")
	root := filepath.Join(top, sub)
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	e := newEnv(t, append([]func(*setup){withConfig(func(c *contract.Config) { c.Roots = []string{root} })}, tweaks...)...)
	e.root = root
	return e, top
}

func ignoredFiles(e *env, extra map[string]any) searchData {
	args := map[string]any{"mode": "text", "query": "needle"}
	for k, v := range extra {
		args[k] = v
	}
	d, _ := search(e, args)
	return d
}

func TestSearchAndListSkipWhatGitIgnoresAndKeepTrackedFiles(t *testing.T) {
	t.Parallel()
	e, top := repoEnv(t, ".")
	e.put(".gitignore", "build/\n*.log\n!keep.log\nsecret.txt\n")
	e.put("src/.gitignore", "gen_*.go\n")
	e.put("src/a.go", "needle\n")
	e.put("src/gen_a.go", "needle\n")
	e.put("build/out.txt", "needle\n")
	e.put("run.log", "needle\n")
	e.put("keep.log", "needle\n")
	e.put("secret.txt", "needle\n")
	e.put("tracked.log", "needle\n")
	e.put("lib/secret.txt", "needle\n")
	e.put(".git/info/exclude", "")
	if err := os.WriteFile(filepath.Join(top, ".git", "info", "exclude"), []byte("local.txt\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.put("local.txt", "needle\n")
	global := filepath.Join(t.TempDir(), "global-ignore")
	if err := os.WriteFile(global, []byte("*.tmp\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, top, "config", "core.excludesFile", global)
	e.put("scratch.tmp", "needle\n")
	gitIn(t, top, "add", "-f", "tracked.log")

	d := ignoredFiles(e, nil)
	if want := []string{"keep.log", "src/a.go", "tracked.log"}; !equal(d.Files, want) || d.Ignore != "git" {
		t.Fatalf("want %v with ignore git, got %v %q", want, d.Files, d.Ignore)
	}
	l := decode[listData](t, e.c.Call("filesystem_list_directory", map[string]any{"depth": 3, "types": []any{"file"}}))
	if want := []string{".gitignore", "keep.log", "src/.gitignore", "src/a.go", "tracked.log"}; !equal(paths(l), want) {
		t.Fatalf("list: want %v, got %v", want, paths(l))
	}
	d = ignoredFiles(e, map[string]any{"include_ignored": true})
	if len(d.Files) != 10 || d.Ignore != "" {
		t.Fatalf("include_ignored searches everything and says nothing: %v %q", d.Files, d.Ignore)
	}
	// The folder asked for is itself ignored: asking for it means searching it.
	d = ignoredFiles(e, map[string]any{"path": "build"})
	if !equal(d.Files, []string{"build/out.txt"}) {
		t.Fatalf("an ignored folder named by path is searched: %v", d.Files)
	}
}

func TestIgnoreRulesHoldWhenTheRootIsASubFolderOfTheRepository(t *testing.T) {
	t.Parallel()
	e, top := repoEnv(t, "pkg/app")
	if err := os.WriteFile(filepath.Join(top, ".gitignore"), []byte("*.out\npkg/app/cache/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.put("a.txt", "needle\n")
	e.put("b.out", "needle\n")
	e.put("cache/c.txt", "needle\n")
	e.put("deep/d.out", "needle\n")
	e.put("deep/e.txt", "needle\n")
	d := ignoredFiles(e, nil)
	if !equal(d.Files, []string{"a.txt", "deep/e.txt"}) || d.Ignore != "git" {
		t.Fatalf("got %v %q", d.Files, d.Ignore)
	}
	d = ignoredFiles(e, map[string]any{"path": "deep"})
	if !equal(d.Files, []string{"deep/e.txt"}) {
		t.Fatalf("a path below the root: %v", d.Files)
	}
}

func TestIgnoreRulesHoldInALinkedWorktreeWhoseGitIsAFile(t *testing.T) {
	t.Parallel()
	needGit(t)
	base, _ := filepath.EvalSymlinks(t.TempDir())
	main := filepath.Join(base, "main")
	if err := os.Mkdir(main, 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, main, "init", "-q")
	if err := os.WriteFile(filepath.Join(main, ".gitignore"), []byte("ignored/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, main, "add", ".gitignore")
	gitIn(t, main, "commit", "-q", "-m", "x")
	tree := filepath.Join(base, "tree")
	gitIn(t, main, "worktree", "add", "-q", tree, "-b", "other")
	if st, err := os.Stat(filepath.Join(tree, ".git")); err != nil || st.IsDir() {
		t.Fatalf(".git of a linked worktree must be a file: %v", err)
	}
	e := newEnv(t, withConfig(func(c *contract.Config) { c.Roots = []string{tree} }))
	e.root = tree
	e.put("ignored/x.txt", "needle\n")
	e.put("kept/y.txt", "needle\n")
	d := ignoredFiles(e, nil)
	if !equal(d.Files, []string{"kept/y.txt"}) || d.Ignore != "git" {
		t.Fatalf("got %v %q", d.Files, d.Ignore)
	}
}

func TestIgnoreRulesHoldInASubmoduleLayoutWithAGitdirFile(t *testing.T) {
	t.Parallel()
	needGit(t)
	base, _ := filepath.EvalSymlinks(t.TempDir())
	// The layout of a submodule: the git folder lives elsewhere and .git is a file that points to it.
	gitDir := filepath.Join(base, "modules", "sub")
	work := filepath.Join(base, "work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(gitDir), 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, base, "init", "-q", "--separate-git-dir", gitDir, work)
	b, err := os.ReadFile(filepath.Join(work, ".git"))
	if err != nil || !strings.HasPrefix(string(b), "gitdir: ") {
		t.Fatalf("want a gitdir file: %q %v", b, err)
	}
	e := newEnv(t, withConfig(func(c *contract.Config) { c.Roots = []string{work} }))
	e.root = work
	e.put(".gitignore", "*.o\n")
	e.put("a.c", "needle\n")
	e.put("a.o", "needle\n")
	d := ignoredFiles(e, nil)
	if !equal(d.Files, []string{"a.c"}) || d.Ignore != "git" {
		t.Fatalf("got %v %q", d.Files, d.Ignore)
	}
}

func TestARootOutsideAnyRepositoryKeepsTheDefaultSkips(t *testing.T) {
	t.Parallel()
	needGit(t)
	e := newEnv(t)
	e.put(".gitignore", "*.o\n") // no repository, so this file means nothing
	e.put("a.c", "needle\n")
	e.put("a.o", "needle\n")
	e.put("node_modules/m.js", "needle\n")
	e.put(".git/config", "needle\n")
	d := ignoredFiles(e, nil)
	if !equal(d.Files, []string{"a.c", "a.o"}) || d.Ignore != "default" {
		t.Fatalf("got %v %q", d.Files, d.Ignore)
	}
	l := e.c.Call("filesystem_list_directory", map[string]any{})
	if !strings.Contains(string(l.Data), `"ignore":"default"`) {
		t.Fatalf("the listing says which rules it used: %s", l.Data)
	}
}

func TestWithoutGitOnThePathTheDefaultSkipsApply(t *testing.T) {
	needGit(t)
	t.Setenv("PATH", t.TempDir()) // not parallel: the environment is the process's
	e := newEnv(t)
	e.put("a.c", "needle\n")
	e.put("node_modules/m.js", "needle\n")
	d := ignoredFiles(e, nil)
	if !equal(d.Files, []string{"a.c"}) || d.Ignore != "default" {
		t.Fatalf("got %v %q", d.Files, d.Ignore)
	}
}

// plantMarker makes core.fsmonitor in the config of the repository a command that creates the
// marker, which git would run by itself on a command that reads the index.
func plantMarker(t *testing.T, repo string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the marker command is a Unix one")
	}
	marker := filepath.Join(t.TempDir(), "marker")
	gitIn(t, repo, "config", "core.fsmonitor", "touch "+marker)
	return marker
}

func TestAConfigThatRunsACommandIsNeverRunBySearchOrList(t *testing.T) {
	t.Parallel()
	e, top := repoEnv(t, ".")
	e.put("a.txt", "needle\n")
	e.put("x.o", "needle\n")
	e.put(".gitignore", "*.o\n")
	gitIn(t, top, "add", "a.txt")
	marker := plantMarker(t, top)
	// The control: git itself, without the server's flags, does run the command on this very call.
	gitIn(t, top, "ls-files", "-z", "--others", "--ignored", "--exclude-standard", "--directory")
	if _, err := os.Stat(marker); err != nil {
		t.Skipf("this git does not run core.fsmonitor for ls-files, so the test shows nothing: %v", err)
	}
	os.Remove(marker)
	d := ignoredFiles(e, nil)
	l := e.c.Call("filesystem_list_directory", map[string]any{"depth": 2})
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("core.fsmonitor ran: the marker exists")
	}
	if !equal(d.Files, []string{"a.txt"}) || d.Ignore != "git" || !l.Success {
		t.Fatalf("the ignore rules still work: %v %q", d.Files, d.Ignore)
	}
}

func TestAPlantedGitFolderInsideTheRootOrAtItIsNeverUsedByGit(t *testing.T) {
	t.Parallel()
	needGit(t)
	marker := filepath.Join(t.TempDir(), "marker")
	plant := func(e *env, dir string) {
		e.put(dir+"/HEAD", "ref: refs/heads/main\n")
		e.put(dir+"/objects/k", "x")
		e.put(dir+"/refs/k", "x")
		e.put(dir+"/config", "[core]\n\tfsmonitor = touch "+marker+"\n")
	}
	// Inside the root, and searched by path: git must not be started in the lookalike.
	e := newEnv(t)
	plant(e, "evil")
	e.put("evil/f.txt", "needle\n")
	if d := ignoredFiles(e, map[string]any{"path": "evil"}); !equal(d.Files, []string{"evil/f.txt"}) {
		t.Fatalf("the files of the folder are still searched: %v", d.Files)
	}
	// At the root itself.
	e = newEnv(t)
	plant(e, ".")
	e.put("f.txt", "needle\n")
	d := ignoredFiles(e, nil)
	e.c.Call("filesystem_list_directory", map[string]any{"depth": 2})
	if d.Ignore != "default" {
		t.Fatalf("a root that looks like a git folder is not asked: %q", d.Ignore)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the planted config ran: the marker exists")
	}
}

// lazyFetchRepo makes a work tree whose .gitignore is marked skip-worktree, deleted from disk, and
// whose blob is deleted from the object store, in a partial clone whose remote is the given URL.
// A git that reads the ignore rules from the index must then fetch the blob, which runs the
// transport of the remote.
func lazyFetchRepo(t *testing.T, url string, extra ...[2]string) (*env, string) {
	e, top := repoEnv(t, ".")
	e.put(".gitignore", "*.o\n")
	gitIn(t, top, "add", ".gitignore")
	gitIn(t, top, "commit", "-q", "-m", "x")
	out, err := exec.Command("git", "-C", top, "rev-parse", "HEAD:.gitignore").Output()
	if err != nil {
		t.Fatal(err)
	}
	h := strings.TrimSpace(string(out))
	gitIn(t, top, "update-index", "--skip-worktree", ".gitignore")
	os.Remove(filepath.Join(top, ".gitignore"))
	if err := os.Remove(filepath.Join(top, ".git", "objects", h[:2], h[2:])); err != nil {
		t.Fatal(err)
	}
	for _, kv := range append([][2]string{{"core.repositoryformatversion", "1"}, {"extensions.partialClone", "origin"},
		{"remote.origin.promisor", "true"}, {"remote.origin.url", url}}, extra...) {
		gitIn(t, top, "config", kv[0], kv[1])
	}
	return e, top
}

func TestAPartialCloneNeverRunsTheCommandOfItsRemoteDuringASearch(t *testing.T) {
	t.Parallel()
	for name, mk := range map[string]func(marker string) (string, [][2]string){
		"ext transport": func(m string) (string, [][2]string) {
			return "ext::sh -c touch% " + m, [][2]string{{"protocol.ext.allow", "always"}}
		},
		"ssh command": func(m string) (string, [][2]string) {
			return "ssh://localhost/x", [][2]string{{"core.sshCommand", "touch " + m + " #"}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			marker := filepath.Join(t.TempDir(), "PWNED")
			url, extra := mk(marker)
			e, top := lazyFetchRepo(t, url, extra...)
			e.put("a.txt", "needle\n")
			// The control: plain git, asked the same thing, does run the command.
			exec.Command("git", "-C", top, "ls-files", "-z", "--others", "--ignored", "--exclude-standard", "--directory").Run()
			if _, err := os.Stat(marker); err != nil {
				t.Skipf("this git does not fetch here, so the test shows nothing: %v", err)
			}
			os.Remove(marker)
			d := ignoredFiles(e, nil)
			e.c.Call("filesystem_list_directory", map[string]any{"depth": 2})
			if _, err := os.Stat(marker); err == nil {
				t.Fatal("the command of the remote ran: PWNED exists")
			}
			if !equal(d.Files, []string{"a.txt"}) {
				t.Fatalf("the search still answers: %v", d.Files)
			}
		})
	}
}

func TestARootInsideAnIgnoredFolderIsStillSearched(t *testing.T) {
	t.Parallel()
	e, top := repoEnv(t, "ignored/sub")
	if err := os.WriteFile(filepath.Join(top, ".gitignore"), []byte("ignored/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.put("a.txt", "needle\n")
	e.put("deep/b.txt", "needle\n")
	d := ignoredFiles(e, nil)
	if !equal(d.Files, []string{"a.txt", "deep/b.txt"}) {
		t.Fatalf("the root is searched even though git ignores it: %v", d.Files)
	}
	l := decode[listData](t, e.c.Call("filesystem_list_directory", map[string]any{"depth": 2}))
	if !equal(paths(l), []string{"a.txt", "deep", "deep/b.txt"}) {
		t.Fatalf("list: %v", paths(l))
	}
}

func TestADotfilesRepositoryThatIgnoresEverythingStillSearchesWhatIsNamed(t *testing.T) {
	t.Parallel()
	e, top := repoEnv(t, ".")
	if err := os.WriteFile(filepath.Join(top, ".gitignore"), []byte("/*\n!/.gitignore\n!/keep\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.put("keep/a.txt", "needle\n")
	e.put("proj/b.txt", "needle\n")
	if d := ignoredFiles(e, nil); !equal(d.Files, []string{"keep/a.txt"}) {
		t.Fatalf("what the rules ignore is skipped: %v", d.Files)
	}
	if d := ignoredFiles(e, map[string]any{"path": "proj"}); !equal(d.Files, []string{"proj/b.txt"}) {
		t.Fatalf("a folder named by path is searched: %v", d.Files)
	}
}

func TestNestedRepositoriesApplyTheirOwnIgnoreRules(t *testing.T) {
	t.Parallel()
	e, top := repoEnv(t, ".")
	e.put("a.txt", "needle\n")
	e.put("sub/.gitignore", "build/\n")
	e.put("sub/keep.txt", "needle\n")
	e.put("sub/build/x.txt", "needle\n")
	e.put("sub/deeper/build/y.txt", "needle\n")
	gitIn(t, filepath.Join(top, "sub"), "init", "-q")
	d := ignoredFiles(e, nil)
	if !equal(d.Files, []string{"a.txt", "sub/deeper/build/y.txt", "sub/keep.txt"}) && !equal(d.Files, []string{"a.txt", "sub/keep.txt"}) {
		t.Fatalf("got %v", d.Files)
	}
	for _, f := range d.Files {
		if strings.Contains(f, "sub/build/") {
			t.Fatalf("the ignore rule of the nested repository was not applied: %v", d.Files)
		}
	}
	// A search that starts inside the nested repository uses its rules too.
	d = ignoredFiles(e, map[string]any{"path": "sub"})
	for _, f := range d.Files {
		if strings.Contains(f, "sub/build/") {
			t.Fatalf("path inside the nested repository: %v", d.Files)
		}
	}
}

func TestNestedRepositoriesThatGitCannotReadAreNamedInAWarning(t *testing.T) {
	t.Parallel()
	e, _ := repoEnv(t, ".")
	for i := 0; i < 18; i++ {
		e.put(fmt.Sprintf("r%02d/.git", i), "not a gitfile\n")
		e.put(fmt.Sprintf("r%02d/f.txt", i), "needle\n")
	}
	r := e.c.Call("filesystem_search", map[string]any{"mode": "text", "query": "needle"})
	if len(r.Warnings) != 1 || !strings.Contains(r.Warnings[0], "r00") || !strings.Contains(r.Warnings[0], "18 nested") {
		t.Fatalf("one short warning that names the folders: %v", r.Warnings)
	}
}

func TestAGitFailureIsWarnedAboutAndTheSummaryNamesTheFilesWithMatches(t *testing.T) {
	t.Parallel()
	e, top := repoEnv(t, ".")
	e.put("a.txt", "needle\nneedle\n")
	e.put("b.txt", "none\n")
	if err := os.WriteFile(filepath.Join(top, ".git", "index"), []byte("garbage"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := e.c.Call("filesystem_search", map[string]any{"mode": "text", "query": "needle", "output_mode": "content"})
	if len(r.Warnings) != 1 || !strings.Contains(r.Warnings[0], "git failed") || !strings.Contains(string(r.Data), `"ignore":"default"`) {
		t.Fatalf("a git failure says so: %v %s", r.Warnings, r.Data)
	}
	if r.Summary != "Found 2 matches in 1 files" {
		t.Fatalf("the summary counts the files of the matches: %q", r.Summary)
	}
}

func TestAPipeNamedGitignoreDoesNotBlockTheSearchForever(t *testing.T) {
	t.Parallel()
	e, top := repoEnvWith(t, ".", withOptions(fsops.Options{GitTimeout: 300 * time.Millisecond}))
	if err := exec.Command("mkfifo", filepath.Join(top, ".gitignore")).Run(); err != nil {
		t.Skipf("no mkfifo: %v", err)
	}
	e.put("a.txt", "needle\n")
	r := e.c.Call("filesystem_search", map[string]any{"mode": "text", "query": "needle"})
	var d searchData
	r.DataInto(t, &d)
	if !r.Success || !equal(d.Files, []string{"a.txt"}) || d.Ignore != "default" || len(r.Warnings) != 1 || !strings.Contains(r.Warnings[0], "did not finish") {
		t.Fatalf("the default rules apply, with a warning: %v %v %+v", r.Success, r.Warnings, d)
	}
	l := e.c.Call("filesystem_list_directory", map[string]any{})
	if !l.Success {
		t.Fatalf("list: %+v", l.Errors)
	}
}

func TestAWorkTreeOutsideTheRootIsNotTrusted(t *testing.T) {
	t.Parallel()
	e, top := repoEnv(t, ".")
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, ".gitignore"), []byte("hidden.txt\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, top, "config", "core.worktree", outside)
	e.put("hidden.txt", "needle\n")
	r := e.c.Call("filesystem_search", map[string]any{"mode": "text", "query": "needle"})
	var d searchData
	r.DataInto(t, &d)
	if !equal(d.Files, []string{"hidden.txt"}) || d.Ignore != "default" || len(r.Warnings) != 1 || !strings.Contains(r.Warnings[0], "work tree") {
		t.Fatalf("git's tree is not the root, so its rules are not used: %v %+v", r.Warnings, d)
	}
}

func TestFileNamesThatAreNotPrecomposedAreIgnoredLikeTheOthers(t *testing.T) {
	t.Parallel()
	e, top := repoEnv(t, ".")
	if err := os.WriteFile(filepath.Join(top, ".gitignore"), []byte("secret*\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.put("secret\u0065\u0301.txt", "needle\n") // e and a combining acute accent
	e.put("plain.txt", "needle\n")
	d := ignoredFiles(e, nil)
	if !equal(d.Files, []string{"plain.txt"}) {
		t.Fatalf("got %q", d.Files)
	}
}
