package fsops_test

import (
	"strings"
	"testing"

	"github.com/is-equal/nudge/internal/contract"
)

func TestAppendAddsTheTextOnItsOwnLineAtTheEnd(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, file, content, want string }{
		{"the file ends with a line end", "one\n", "two\n", "one\ntwo\n"},
		{"the file does not end with a line end", "one", "two\n", "one\ntwo\n"},
		{"the file is empty", "", "two", "two"},
		{"the file has CRLF line ends", "one\r\ntwo", "a\nb\n", "one\r\ntwo\r\na\r\nb\r\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			e.put("a.txt", c.file)
			r, d := e.apply(changes(ch("op", "append", "path", "a.txt", "content", c.content)))
			if !r.Success || d.Results[0].Change != "modified" || e.get("a.txt") != c.want {
				t.Fatalf("got %q, want %q: %+v", e.get("a.txt"), c.want, r.Errors)
			}
			if r := e.c.Call("filesystem_restore_backup", map[string]any{"backup_id": d.BackupID}); !r.Success || e.get("a.txt") != c.file {
				t.Fatalf("the backup must undo the append: %q %+v", e.get("a.txt"), r.Errors)
			}
		})
	}
}

func TestAppendRefusesAMissingFileAnEmptyTextAndAStaleHash(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withNudge("secret_files:\n  - .env\n"))
	e.put("a.txt", "one\n")
	e.put(".env", "A=1\n")
	for _, c := range []struct {
		change map[string]any
		code   contract.Code
		text   string
	}{
		{ch("op", "append", "path", "gone.txt", "content", "x"), contract.ResourceNotFound, "op write"},
		{ch("op", "append", "path", "a.txt", "content", ""), contract.InvalidArgument, "empty"},
		{ch("op", "append", "path", "a.txt"), contract.InvalidArgument, "content"},
		{ch("op", "append", "path", "a.txt", "content", "x", "expected_sha256", sum("old\n")), contract.ConcurrentModification, "without expected_sha256"},
		{ch("op", "append", "path", ".env", "content", "x"), contract.PathNotAllowed, "secret"},
	} {
		r, _ := e.apply(changes(c.change))
		if got := message(t, r.Errors, c.code); r.Success || !strings.Contains(got, c.text) {
			t.Errorf("%v: got %q", c.change, got)
		}
	}
	if e.get("a.txt") != "one\n" || e.exists("gone.txt") || e.get(".env") != "A=1\n" {
		t.Fatal("a refused append must change nothing")
	}
}

func TestARetriedAppendIsNotAddedTwiceButANewOneIs(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "one\n")
	call := changes(ch("op", "append", "path", "a.txt", "content", "- item\n"))
	e.apply(call)
	r, _ := e.apply(call)
	d := decode[noted](t, r)
	if !r.Success || d.Results[0].Change != "unchanged" || !strings.Contains(d.Results[0].Note, "expected_sha256") || e.get("a.txt") != "one\n- item\n" {
		t.Fatalf("a retry must add nothing: %q %s", e.get("a.txt"), r.Data)
	}
	r, _ = e.apply(changes(ch("op", "append", "path", "a.txt", "content", "- item\n", "expected_sha256", sum("one\n- item\n"))))
	if !r.Success || e.get("a.txt") != "one\n- item\n- item\n" {
		t.Fatalf("with the current hash the same text is added again: %q", e.get("a.txt"))
	}
	e.apply(changes(ch("op", "append", "path", "a.txt", "content", "end\n")))
	if r, _ = e.apply(call); !r.Success || e.get("a.txt") != "one\n- item\n- item\nend\n- item\n" {
		t.Fatalf("after another change the same text is a new append: %q", e.get("a.txt"))
	}
}

func TestARetriedBatchWithSeveralChangesOfOneFileChangesNothing(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "one\n")
	call := changes(
		ch("op", "append", "path", "a.txt", "content", "A\n"),
		ch("op", "edit", "path", "a.txt", "edits", edits("one", "ONE")),
		ch("op", "append", "path", "a.txt", "content", "B\n"))
	for i := range 2 {
		r, _ := e.apply(call)
		if !r.Success || e.get("a.txt") != "ONE\nA\nB\n" {
			t.Fatalf("call %d: got %q %+v", i, e.get("a.txt"), r.Errors)
		}
	}
}

func TestAnEditWithoutAHashWorksAfterAnotherWriterChangedAnotherPart(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "top\nmiddle\nend by someone else\n")
	stale := ch("op", "edit", "path", "a.txt", "edits", edits("top", "TOP"), "expected_sha256", sum("top\nmiddle\nend\n"))
	r, _ := e.apply(changes(stale))
	if got := message(t, r.Errors, contract.ConcurrentModification); r.Success || !strings.HasSuffix(got, "or send this edit without expected_sha256, which it does not need") {
		t.Fatalf("got %q", got)
	}
	delete(stale, "expected_sha256")
	if r, _ = e.apply(changes(stale)); !r.Success || e.get("a.txt") != "TOP\nmiddle\nend by someone else\n" {
		t.Fatalf("got %q %+v", e.get("a.txt"), r.Errors)
	}
}
