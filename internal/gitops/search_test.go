package gitops_test

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/is-equal/nudge/internal/contract"
	"github.com/is-equal/nudge/internal/mcptest"
)

type searchData struct {
	Commits []struct {
		SHA       string `json:"sha"`
		Subject   string `json:"subject"`
		InMessage bool   `json:"in_message"`
		Files     []struct {
			Path   string `json:"path"`
			Change string `json:"change"`
			Lines  []int  `json:"lines"`
			Count  int    `json:"count"`
		} `json:"files"`
		FilesOmitted int `json:"files_omitted"`
	} `json:"commits"`
	Scanned     int  `json:"commits_scanned"`
	Complete    bool `json:"complete"`
	NextSkip    int  `json:"next_skip"`
	SecretFiles []struct {
		Path    string `json:"path"`
		SHA     string `json:"sha"`
		Commits int    `json:"commits"`
	} `json:"secret_files"`
}

// hits writes the result as "sha7 change path:lines" lines, or "sha7 message".
func hits(t *testing.T, r mcptest.Reply) (string, searchData) {
	t.Helper()
	var d searchData
	r.DataInto(t, &d)
	var out []string
	for _, c := range d.Commits {
		if c.InMessage {
			out = append(out, c.SHA[:7]+" message")
		}
		for _, f := range c.Files {
			out = append(out, fmt.Sprintf("%s %s %s:%v", c.SHA[:7], f.Change, f.Path, f.Lines))
		}
	}
	return strings.Join(out, "\n"), d
}

func wantHits(t *testing.T, c *mcptest.Client, a args, want ...string) searchData {
	t.Helper()
	got, d := hits(t, ok(t, c, "git_search_history", a))
	if got != strings.Join(want, "\n") {
		t.Fatalf("%v\n got: %q\nwant: %q", a, got, want)
	}
	return d
}

func TestSearchHistoryFindsAddedAndRemovedLinesAndMessages(t *testing.T) {
	t.Parallel()
	dir := newRepo(t)
	one := commitFile(t, dir, "a.txt", "one\nAcme Corp\nthree\nacme\n", "feat: first")
	two := commitFile(t, dir, "a.txt", "one\nthree\nacme\n", "fix: remove the name")
	three := commitFile(t, dir, "my file ã.txt", "Acme\r\n", "docs: say Acme here")
	c := connect(t, dir)
	add1, rem2, add3 := one[:7]+" added a.txt:[2]", two[:7]+" removed a.txt:[2]", three[:7]+" added my file ã.txt:[1]"
	msg3 := three[:7] + " message"

	r := ok(t, c, "git_search_history", args{"query": "Acme"})
	if strings.Contains(string(r.Data), "Acme") {
		t.Errorf("the answer must not hold the matching text: %s", r.Data)
	}
	d := wantHits(t, c, args{"query": "Acme"}, msg3, add3, add1)
	if !d.Complete || d.Scanned != 3 || d.Commits[1].Subject != "feat: first" {
		t.Errorf("want 3 commits, complete, with the subject: %+v", d)
	}
	wantHits(t, c, args{"query": "Acme", "change": "removed"}, msg3, rem2)
	wantHits(t, c, args{"query": "Acme", "change": "both"}, msg3, add3, rem2, add1)
	wantHits(t, c, args{"query": "acme", "case_sensitive": false, "paths": []string{"a.txt"}}, one[:7]+" added a.txt:[2 4]")
	wantHits(t, c, args{"query": "^A.me$", "regex": true}, add3)
	wantHits(t, c, args{"query": "A.me"})
	wantHits(t, c, args{"query": "Acme", "revision": one + ".." + two})
	wantCode(t, c.Call("git_search_history", args{"query": "(", "regex": true}), contract.InvalidArgument)
	wantCode(t, c.Call("git_search_history", args{"query": "a\nb"}), contract.InvalidArgument)
	wantCode(t, c.Call("git_search_history", args{"query": "a", "all": true, "revision": "HEAD"}), contract.InvalidArgument)
	wantCode(t, c.Call("git_search_history", args{"query": "a", "revision": "--all"}), contract.InvalidArgument)
	wantHits(t, connect(t, newRepo(t)), args{"query": "x"})
}

func TestSearchHistoryReadsContentThatLooksLikeDiffHeaders(t *testing.T) {
	t.Parallel()
	dir := newRepo(t)
	first := commitFile(t, dir, "a.sql", "-- old NEEDLE\n++ b/x\n@@ -1 +1 @@\nend", "feat: a")
	second := commitFile(t, dir, "a.sql", "diff --git a/z b/z\n\x1eNEEDLE\nend", "feat: b")
	wantHits(t, connect(t, dir), args{"query": "NEEDLE", "change": "both"},
		second[:7]+" removed a.sql:[1]", second[:7]+" added a.sql:[2]", first[:7]+" added a.sql:[1]")
}

func TestSearchHistoryReportsOnlyWhatAMergeItselfAdded(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	git(t, dir, "switch", "-q", "-c", "side")
	side := commitFile(t, dir, "a.txt", "one\ntwo\nthree\nNEEDLE side\n", "feat: side")
	git(t, dir, "switch", "-q", "main")
	commitFile(t, dir, "b.txt", "b\n", "feat: main")
	git(t, dir, "merge", "-q", "--no-commit", "side")
	write(t, dir, "a.txt", "one\nNEEDLE evil\ntwo\nthree\nNEEDLE side\n")
	write(t, dir, "new.txt", "NEEDLE new\n")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "merge side")
	merge := git(t, dir, "rev-parse", "HEAD")
	wantHits(t, connect(t, dir), args{"query": "NEEDLE"},
		merge[:7]+" added a.txt:[2]", merge[:7]+" added new.txt:[1]", side[:7]+" added a.txt:[4]")
}

func TestSearchHistoryWithAllReadsOtherBranchesTagsAndDiscardedSides(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	base := git(t, dir, "rev-parse", "HEAD")
	git(t, dir, "switch", "-q", "-c", "side")
	side := commitFile(t, dir, "a.txt", "NEEDLE\n", "feat: side")
	git(t, dir, "switch", "-q", "main")
	c := connect(t, dir)
	wantHits(t, c, args{"query": "NEEDLE"})
	wantHits(t, c, args{"query": "NEEDLE", "all": true}, side[:7]+" added a.txt:[1]")
	// A merge that keeps nothing of the side: plain git log with a path would leave the side out.
	git(t, dir, "merge", "-q", "-s", "ours", "-m", "merge", "side")
	wantHits(t, c, args{"query": "NEEDLE", "paths": []string{"a.txt"}}, side[:7]+" added a.txt:[1]")
	git(t, dir, "tag", "keep")
	git(t, dir, "branch", "-q", "-D", "side")
	git(t, dir, "reset", "-q", "--hard", base)
	wantHits(t, c, args{"query": "NEEDLE", "all": true}, side[:7]+" added a.txt:[1]")
}

func TestSearchHistoryNeverMatchesASecretFileButSaysThatItWasCommitted(t *testing.T) {
	t.Parallel()
	dir, _, second := oldCheckout(t)
	git(t, dir, "checkout", "-q", "main")
	git(t, dir, "mv", "config/creds.txt", "notes.txt")
	git(t, dir, "commit", "-q", "-m", "chore: move")
	moved := git(t, dir, "rev-parse", "HEAD")
	c := connect(t, dir)
	// The content is found under the name that is not secret, and never under the secret one.
	d := wantHits(t, c, args{"query": "s3cr3t", "change": "both"}, moved[:7]+" added notes.txt:[1]")
	if len(d.SecretFiles) != 1 || d.SecretFiles[0].Path != "config/creds.txt" || d.SecretFiles[0].SHA != second || d.SecretFiles[0].Commits != 2 {
		t.Errorf("want the secret file with its newest commit, without the removal: %+v", d.SecretFiles)
	}
	hit := ok(t, c, "git_search_history", args{"query": "s3cr3t-two", "revision": second})
	miss := ok(t, c, "git_search_history", args{"query": "s3cr3t-xxx", "revision": second})
	if string(hit.Data) != string(miss.Data) || strings.Join(hit.Warnings, "") != strings.Join(miss.Warnings, "") {
		t.Errorf("a right and a wrong guess at a secret must look the same\n%s %v\n%s %v", hit.Data, hit.Warnings, miss.Data, miss.Warnings)
	}
}

func TestSearchHistoryWarnsAboutWhatItDidNotSearch(t *testing.T) {
	t.Parallel()
	dir := newRepo(t)
	commitFile(t, dir, "blob.bin", "NEEDLE\x00", "feat: binary")
	long := commitFile(t, dir, "long.txt", "NEEDLE"+strings.Repeat("x", 1<<20)+"TAIL\nTAIL\n", "feat: long")
	c := connect(t, dir)
	r := ok(t, c, "git_search_history", args{"query": "NEEDLE"})
	if got, _ := hits(t, r); got != long[:7]+" added long.txt:[1]" {
		t.Errorf("got %q", got)
	}
	w := strings.Join(r.Warnings, "\n")
	if !strings.Contains(w, "blob.bin") || !strings.Contains(w, "1 line(s) are longer") {
		t.Errorf("want warnings about the binary file and the long line: %q", w)
	}
	wantHits(t, c, args{"query": "TAIL"}, long[:7]+" added long.txt:[2]")
}

func TestSearchHistoryIgnoresConfigThatChangesTheOutputOfGit(t *testing.T) {
	t.Parallel()
	dir := newRepo(t)
	root := commitFile(t, dir, "old ã.txt", "NEEDLE\nb\nc\nd\n", "feat: root")
	git(t, dir, "mv", "old ã.txt", "new.txt")
	git(t, dir, "commit", "-q", "-m", "chore: move")
	moved := git(t, dir, "rev-parse", "HEAD")
	for _, kv := range [][2]string{{"diff.noprefix", "true"}, {"diff.mnemonicPrefix", "true"}, {"diff.renames", "copies"}, {"diff.external", "/bin/false"},
		{"color.ui", "always"}, {"log.showRoot", "false"}, {"log.showSignature", "true"}, {"log.follow", "true"}, {"log.diffMerges", "off"}, {"core.quotePath", "true"},
		{"diff.context", "9"}, {"diff.interHunkContext", "9"}, {"diff.submodule", "log"}, {"format.pretty", "oneline"}, {"i18n.logOutputEncoding", "ISO-8859-1"},
		{"diff.up.textconv", "tr a-z A-Z <"}, {"diff.up.command", "/bin/false"}} {
		git(t, dir, "config", kv[0], kv[1])
	}
	write(t, dir, ".git/info/attributes", "*.txt diff=up\n")
	c := connect(t, dir)
	wantHits(t, c, args{"query": "NEEDLE"}, moved[:7]+" added new.txt:[1]", root[:7]+" added old ã.txt:[1]")
	wantHits(t, c, args{"query": "B"})
	wantHits(t, c, args{"query": "NEEDLE", "paths": []string{"new.txt"}}, moved[:7]+" added new.txt:[1]")
}

func TestSearchHistoryPagesWithoutLosingOrRepeatingACommit(t *testing.T) {
	t.Parallel()
	dir := newRepo(t)
	for i := range 40 {
		content := fmt.Sprintf("NEEDLE %d\n", i)
		if i%4 == 3 {
			content = fmt.Sprintf("nothing %d\n", i)
		}
		commitFile(t, dir, "f.txt", content, fmt.Sprintf("feat: %d %s", i, strings.Repeat("s", 100)))
	}
	for name, c := range map[string]struct {
		client *mcptest.Client
		limit  int
	}{"limit": {connect(t, dir), 7}, "response budget": {smallResponses(t, dir), 500}} {
		seen, skip, pages := map[string]bool{}, 0, 0
		for {
			pages++
			_, d := hits(t, ok(t, c.client, "git_search_history", args{"query": "NEEDLE", "limit": c.limit, "skip": skip}))
			for _, x := range d.Commits {
				if seen[x.SHA] {
					t.Fatalf("%s: %s came twice", name, x.SHA)
				}
				seen[x.SHA] = true
			}
			if d.Complete {
				break
			}
			if d.NextSkip <= skip {
				t.Fatalf("%s: next_skip %d does not move", name, d.NextSkip)
			}
			skip = d.NextSkip
		}
		if len(seen) != 30 || pages < 2 {
			t.Errorf("%s: want 30 commits over several pages, got %d in %d", name, len(seen), pages)
		}
	}
}

func TestSearchHistoryCutsOneHugeCommitToTheBudget(t *testing.T) {
	t.Parallel()
	dir := newRepo(t)
	for i := range 150 {
		write(t, dir, fmt.Sprintf("d/%03d.txt", i), "NEEDLE\n")
	}
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "feat: many")
	_, d := hits(t, ok(t, smallResponses(t, dir), "git_search_history", args{"query": "NEEDLE"}))
	if len(d.Commits) != 1 || len(d.Commits[0].Files)+d.Commits[0].FilesOmitted != 150 || !d.Complete {
		t.Fatalf("want one commit with every file listed or counted: %+v", d)
	}
}

// This test must not run in parallel: it changes PATH.
func TestSearchHistoryThatTimesOutSaysWhereToGoOn(t *testing.T) {
	dir := seededRepo(t)
	for i := range 3 {
		commitFile(t, dir, "f.txt", fmt.Sprintf("NEEDLE %d\n", i), "feat: x")
	}
	real := lookGit(t)
	bin := t.TempDir()
	// The log prints two commits and the start of a third, then hangs.
	script := "#!/bin/sh\nif [ \"$1\" = log ]; then " + real + " \"$@\" | head -c 900; sleep 30; fi\nexec " + real + " \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	r := shortTimeout(t, dir, 2*time.Second).Call("git_search_history", args{"query": "NEEDLE"})
	wantCode(t, r, contract.OperationTimeout)
	var d searchData
	if err := json.Unmarshal(r.Data, &d); err != nil {
		t.Fatal(err)
	}
	if d.Complete || d.Scanned == 0 || len(d.Commits) != d.Scanned || d.NextSkip != d.Scanned || !strings.HasPrefix(r.Summary, "Incomplete") {
		t.Fatalf("want the whole commits read so far, marked incomplete: %s %+v", r.Summary, d)
	}
}

func lookGit(t *testing.T) string {
	t.Helper()
	p, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	return p
}
