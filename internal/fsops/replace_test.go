package fsops_test

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/is-equal/nudge/internal/contract"
	"github.com/is-equal/nudge/internal/fsops"
	"github.com/is-equal/nudge/internal/mcptest"
)

type replaceData struct {
	Applied        bool `json:"applied"`
	AlreadyApplied bool `json:"already_applied"`
	FilesMatched   int  `json:"files_matched"`
	FilesChanged   int  `json:"files_changed"`
	Matches        int  `json:"matches"`
	FilesTruncated bool `json:"files_truncated"`
	Files          []struct {
		Path    string `json:"path"`
		Matches int    `json:"matches"`
		Changes []struct {
			Line          int
			Before, After string
		} `json:"changes"`
	} `json:"files"`
	StateToken string `json:"state_token"`
	BackupID   string `json:"backup_id"`
	RolledBack bool   `json:"rolled_back"`
}

func (e *env) replace(args map[string]any) (mcptest.Reply, replaceData) {
	e.t.Helper()
	r := e.c.Call("filesystem_replace", args)
	var d replaceData
	if string(r.Data) != "null" {
		r.DataInto(e.t, &d)
	}
	return r, d
}

// replaceAll previews and then applies with the token.
func (e *env) replaceAll(args map[string]any) (mcptest.Reply, replaceData) {
	e.t.Helper()
	r, d := e.replace(args)
	if !r.Success || d.StateToken == "" {
		e.t.Fatalf("preview: %+v %s", r.Errors, r.Data)
	}
	args["state_token"] = d.StateToken
	return e.replace(args)
}

func TestReplacePreviewsWithoutChangingThenAppliesAndCanBeUndone(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("docs/a.md", "use foo here\nand foo, foo\nno\n")
	e.put("b.md", "foo\n")
	e.put("c.md", "nothing\n")
	before := snapshot(t, e.root)
	r, d := e.replace(ch("old_text", "foo", "new_text", "bar"))
	if !r.Success || d.Applied || d.FilesMatched != 2 || d.Matches != 4 || len(d.Files) != 2 || snapshot(t, e.root) != before {
		t.Fatalf("a preview counts and changes nothing: %+v %s", r.Errors, r.Data)
	}
	if got := fmt.Sprintf("%+v", d.Files); got != "[{Path:b.md Matches:1 Changes:[{Line:1 Before:foo After:bar}]} "+
		"{Path:docs/a.md Matches:3 Changes:[{Line:1 Before:use foo here After:use bar here} {Line:2 Before:and foo, foo After:and bar, bar}]}]" {
		t.Fatalf("got %s", got)
	}
	r, d = e.replace(ch("old_text", "foo", "new_text", "bar", "state_token", d.StateToken))
	if !r.Success || !d.Applied || d.FilesChanged != 2 || d.Matches != 4 || e.get("docs/a.md") != "use bar here\nand bar, bar\nno\n" || e.get("b.md") != "bar\n" {
		t.Fatalf("%+v %s", r.Errors, r.Data)
	}
	if r := e.c.Call("filesystem_restore_backup", map[string]any{"backup_id": d.BackupID}); !r.Success || snapshot(t, e.root) != before {
		t.Fatalf("the backup must undo every file: %+v", r.Errors)
	}
}

func TestReplaceResults(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, file string
		args       map[string]any
		want       string
	}{
		{"a word is not replaced inside a longer one, accents included", "cat concat cat_ gação cat.\n", ch("old_text", "cat", "new_text", "dog", "whole_word", true), "dog concat cat_ gação dog.\n"},
		{"an accented letter is part of a word", "a ação a\n", ch("old_text", "a", "new_text", "x", "whole_word", true), "x ação x\n"},
		{"special characters are literal without regex", "a.b axb $1\n", ch("old_text", "a.b", "new_text", "$1"), "$1 axb $1\n"},
		{"text over two lines", "one\ntwo\nthree\n", ch("old_text", "one\ntwo", "new_text", "1"), "1\nthree\n"},
		{"groups", "for file in X; do\n", ch("old_text", `for (\w+) in`, "new_text", "for ${1}_path in", "regex", true), "for file_path in X; do\n"},
		{"a named group and a dollar", "cost 5\n", ch("old_text", `cost (?P<n>\d)`, "new_text", "$$${n}", "regex", true), "$5\n"},
		{"comment lines are removed whole", "# a\nkey: 1\n  # b\nurl: x#y\n", ch("old_text", `^\s*#.*\n`, "new_text", "", "regex", true), "key: 1\nurl: x#y\n"},
		{"a line anchor on CRLF", "a;\r\nb;\r\n", ch("old_text", `;$`, "new_text", "\nend", "regex", true), "a\r\nend\r\nb\r\nend\r\n"},
		{"mixed line ends stay as they are", "a x\r\nb x\n", ch("old_text", "x", "new_text", "y"), "a y\r\nb y\n"},
		{"an empty match inserts at each line", "a\nb", ch("old_text", "^", "new_text", "> ", "regex", true), "> a\n> b"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			e.put("f.txt", c.file)
			if r, d := e.replaceAll(c.args); !r.Success || !d.Applied || e.get("f.txt") != c.want {
				t.Fatalf("got %q, want %q: %+v", e.get("f.txt"), c.want, r.Errors)
			}
		})
	}
}

func TestReplaceRefusesABadExpressionOrGroup(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("f.txt", "ab\n")
	for _, c := range []struct {
		args map[string]any
		text string
	}{
		{ch("old_text", "(a", "new_text", "", "regex", true), "not a valid regular expression"},
		{ch("old_text", "(a)", "new_text", "$1x", "regex", true), "${1}"},
		{ch("old_text", "(a)", "new_text", "$2", "regex", true), "$$ for a dollar"},
		{ch("old_text", "a", "new_text", "", "regex", true, "whole_word", true), `\b`},
		{ch("old_text", "a", "new_text", "", "glob", "["), "glob"},
	} {
		r, _ := e.replace(c.args)
		if got := message(t, r.Errors, contract.InvalidArgument); r.Success || !strings.Contains(got, c.text) {
			t.Errorf("%v: got %q", c.args, got)
		}
	}
	r, _ := e.replace(ch("old_text", "(a)", "new_text", `\1`, "regex", true))
	if !r.Success || len(r.Warnings) != 1 || !strings.Contains(r.Warnings[0], "${1}") {
		t.Fatalf("a sed group is plain text, with a warning: %v", r.Warnings)
	}
}

func TestReplaceChoosesTheFiles(t *testing.T) {
	t.Parallel()
	files := []string{"a.md", "src/b.go", "src/b.md", "lib/c.go", "node_modules/d.go"}
	for _, c := range []struct {
		name string
		args map[string]any
		want string
	}{
		{"all but the excluded folders", ch(), "a.md lib/c.go src/b.go src/b.md"},
		{"a glob", ch("glob", "src/**/*.md"), "src/b.md"},
		{"extensions", ch("extensions", []any{"go"}), "lib/c.go src/b.go"},
		{"a file and a folder, each file once", ch("paths", []any{"src/b.go", "src", "a.md"}), "src/b.go src/b.md a.md"},
		{"other excluded folders", ch("exclude_dirs", []any{"src", "lib"}), "a.md node_modules/d.go"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			for _, p := range files {
				e.put(p, "x\n")
			}
			c.args["old_text"], c.args["new_text"] = "x", "y"
			r, d := e.replace(c.args)
			var got []string
			for _, f := range d.Files {
				got = append(got, f.Path)
			}
			if !r.Success || strings.Join(got, " ") != c.want {
				t.Fatalf("got %v, want %s: %+v", got, c.want, r.Errors)
			}
		})
	}
}

func TestReplaceNeverTouchesSecretBinaryOrLargeFilesAndCountsThem(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withNudge("secret_files:\n  - .env\n"), withOptions(fsops.Options{MaxFileBytes: 100}))
	e.put(".env", "foo\n")
	e.put("bin", "foo\x00")
	e.put("big.txt", strings.Repeat("foo\n", 50))
	e.put("a.txt", "foo\n")
	r, d := e.replaceAll(ch("old_text", "foo", "new_text", "bar"))
	all := strings.Join(r.Warnings, "|")
	if !r.Success || d.FilesChanged != 1 || e.get("a.txt") != "bar\n" || e.get(".env") != "foo\n" || e.get("bin") != "foo\x00" {
		t.Fatalf("%+v %s", r.Errors, r.Data)
	}
	for _, w := range []string{"1 secret files", "1 binary", "1 files over the file size limit"} {
		if !strings.Contains(all, w) {
			t.Errorf("no warning %q in %v", w, r.Warnings)
		}
	}
	if r, _ := e.replace(ch("old_text", "foo", "new_text", "bar", "paths", []any{".env"})); r.Success || !r.HasError(contract.PathNotAllowed) {
		t.Fatalf("a named secret file is refused: %+v", r.Errors)
	}
	if r, _ := e.replace(ch("old_text", "bar", "new_text", strings.Repeat("z", 99)+"zz", "paths", []any{"a.txt"})); r.Success || !r.HasError(contract.LimitExceeded) {
		t.Fatalf("a result over the limit is refused: %+v", r.Errors)
	}
}

func TestReplaceRefusesPathsThatReachOutsideOrThroughASymlink(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("real/a.txt", "foo\n")
	e.put(".git/config", "foo\n")
	e.link("ln.txt", "real/a.txt")
	e.link("lndir", "real")
	writeFile(filepath.Join(e.outside, "o.txt"), "foo\n")
	for p, code := range map[string]contract.Code{".git/config": contract.PathNotAllowed, "ln.txt": contract.InvalidState, "lndir": contract.PathNotAllowed,
		filepath.Join(e.outside, "o.txt"): contract.PathNotAllowed, "gone": contract.ResourceNotFound} {
		if r, _ := e.replace(ch("old_text", "foo", "new_text", "bar", "paths", []any{p})); r.Success || !r.HasError(code) {
			t.Errorf("%s: want %s: %+v", p, code, r.Errors)
		}
	}
}

func TestReplaceFailsWhenAMatchingFileChangedAfterThePreview(t *testing.T) {
	t.Parallel()
	args := func() map[string]any { return ch("old_text", "foo", "new_text", "bar") }
	for name, change := range map[string]func(e *env, a map[string]any){
		"a matching file changed": func(e *env, _ map[string]any) { e.put("a.txt", "foo and more\n") },
		"a new file matches":      func(e *env, _ map[string]any) { e.put("new.txt", "foo\n") },
		"the arguments changed":   func(_ *env, a map[string]any) { a["new_text"] = "baz" },
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.put("a.txt", "foo\n")
			e.put("b.txt", "foo\n")
			_, d := e.replace(args())
			a := args()
			a["state_token"] = d.StateToken
			change(e, a)
			r, _ := e.replace(a)
			if r.Success || !r.HasError(contract.ConcurrentModification) || e.get("b.txt") != "foo\n" {
				t.Fatalf("want CONCURRENT_MODIFICATION and no change: %+v", r.Errors)
			}
		})
	}
	e := newEnv(t)
	e.put("a.txt", "foo\n")
	_, d := e.replace(args())
	e.put("other.txt", "no match\n")
	a := args()
	a["state_token"] = d.StateToken
	if r, _ := e.replace(a); !r.Success || e.get("a.txt") != "bar\n" {
		t.Fatalf("a file that does not match does not matter: %+v", r.Errors)
	}
}

func TestARetriedReplaceIsNotAppliedTwice(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "foo\n")
	args := ch("old_text", "foo", "new_text", "foobar") // the result matches again
	_, first := e.replaceAll(args)
	r, d := e.replace(args)
	if !r.Success || !d.AlreadyApplied || d.FilesChanged != 0 || d.BackupID != first.BackupID || e.get("a.txt") != "foobar\n" {
		t.Fatalf("got %q %+v %s", e.get("a.txt"), r.Errors, r.Data)
	}
	// After an undo the files are those of the preview again, so the token applies again.
	e.c.Call("filesystem_restore_backup", map[string]any{"backup_id": first.BackupID})
	if r, d = e.replace(args); !r.Success || d.FilesChanged != 1 || e.get("a.txt") != "foobar\n" {
		t.Fatalf("got %q %s", e.get("a.txt"), r.Data)
	}
}

func TestReplaceRollsBackWhenOneFileCannotBeWritten(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a/a.txt", "foo\n")
	e.put("b/b.txt", "foo\n")
	e.lock("b")
	before := snapshot(t, e.root)
	r, d := e.replaceAll(ch("old_text", "foo", "new_text", "bar"))
	if r.Success || len(r.Errors) != 1 || r.Errors[0].Code != contract.PermissionDenied || !d.RolledBack || d.BackupID != "" || d.Applied || d.FilesChanged != 0 || snapshot(t, e.root) != before {
		t.Fatalf("%+v %s", r.Errors, r.Data)
	}
}

func TestReplaceInManyFilesFitsTheResponseAndStopsAtTheFileLimit(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withConfig(func(c *contract.Config) { c.MaxResponseBytes = 8192 }))
	for i := range 300 {
		e.put(fmt.Sprintf("pages/a-page-with-a-long-name-%03d.md", i), "foo "+strings.Repeat("long line ", 50)+"\n")
	}
	args := ch("old_text", "foo", "new_text", "bar")
	r, d := e.replace(args)
	if !r.Success || d.FilesMatched != 300 || d.Matches != 300 || !d.FilesTruncated || len(d.Files) == 0 || len(r.Warnings) != 0 {
		t.Fatalf("the totals are exact and the list is cut: %+v %v", r.Errors, r.Warnings)
	}
	args["state_token"] = d.StateToken
	if r, d = e.replace(args); !r.Success || d.FilesChanged != 300 || d.BackupID == "" {
		t.Fatalf("%+v %s", r.Errors, r.Data)
	}
	for i := range 701 {
		e.put(fmt.Sprintf("more/%d.md", i), "bar\n")
	}
	if r, _ := e.replace(ch("old_text", "bar", "new_text", "foo")); r.Success || !r.HasError(contract.LimitExceeded) {
		t.Fatalf("1001 files are over the limit: %+v", r.Errors)
	}
}
