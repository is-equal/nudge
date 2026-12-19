package fsops_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/is-equal/nudge/internal/contract"
)

func message(t *testing.T, errs []contract.Error, code contract.Code) string {
	t.Helper()
	for _, x := range errs {
		if x.Code == code {
			return x.Message
		}
	}
	t.Fatalf("want %s: %+v", code, errs)
	return ""
}

func TestAnEditThatMissesSaysWhichLinesToReadAgain(t *testing.T) {
	t.Parallel()
	file := "package a\n\nfunc A() {\n\treturn 1\n}\n\nfunc B() {\n\treturn 2\n}\n"
	for _, c := range []struct {
		name, old, want string
	}{
		{"only the indentation differs", "func B() {\n    return 2\n}",
			"change 0: edit 0: old_text was not found; lines 7-9 hold it with other spaces, tabs or indentation: read them again and copy them exactly"},
		{"one line differs", "func B() {\n\treturn 3\n}",
			"change 0: edit 0: old_text was not found; the closest text is at lines 7-9, where 2 of its 3 lines match: read them again and copy them exactly"},
		{"no line is in the file", "func C() {\n\treturn 4",
			"change 0: edit 0: old_text was not found, and no line of it is in the file; read the file again and copy the text exactly"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			e.put("a.go", file)
			r, _ := e.apply(changes(ch("op", "edit", "path", "a.go", "edits", edits(c.old, "x"))))
			if got := message(t, r.Errors, contract.ContentMismatch); got != c.want {
				t.Fatalf("got  %q\nwant %q", got, c.want)
			}
			if e.get("a.go") != file {
				t.Fatal("a missed edit must leave the file")
			}
		})
	}
}

func TestAnEditThatMissesAfterAnotherNamesTheEditedText(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "one\ntwo\nthree\n")
	r, _ := e.apply(changes(ch("op", "edit", "path", "a.txt", "edits", []any{
		map[string]any{"old_text": "one\n", "new_text": ""},
		map[string]any{"old_text": "two\nthree!", "new_text": "x"},
	})))
	want := "change 0: edit 1: old_text was not found; the closest text is at lines 1-2 of the text after the earlier edits, where 1 of its 2 lines match: read them again and copy them exactly"
	if got := message(t, r.Errors, contract.ContentMismatch); got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

func TestAPathOutsideTheProjectPointsToTheAgentToolsButASecretFileDoesNot(t *testing.T) {
	t.Parallel()
	e := newEnv(t, func(s *setup) { s.nudge = "secret_files:\n  - .env\n" })
	e.put(".env", "TOKEN=x\n")
	const hint = "use your agent tool's own file tools"
	for _, p := range []string{filepath.Join(e.outside, "notes.md"), "../outside/notes.md"} {
		r := e.c.Call("filesystem_read_files", map[string]any{"items": []any{ch("path", p)}})
		if got := message(t, r.Errors, contract.PathNotAllowed); !strings.HasSuffix(got, "for a file outside the project, such as your memory, plans or scratch files, "+hint) {
			t.Errorf("%s: got %q", p, got)
		}
	}
	for _, p := range []string{".env", ".git/config"} {
		r := e.c.Call("filesystem_read_files", map[string]any{"items": []any{ch("path", p)}})
		if got := message(t, r.Errors, contract.PathNotAllowed); strings.Contains(got, hint) {
			t.Errorf("%s: a refused file inside the project must not point elsewhere: %q", p, got)
		}
	}
}
