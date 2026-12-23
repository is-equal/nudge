package fsops_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/is-equal/nudge/internal/contract"
)

type noted struct {
	Results []struct {
		Success bool   `json:"success"`
		Change  string `json:"change"`
		Note    string `json:"note"`
	} `json:"results"`
}

func TestWriteOverAnExistingFileNeedsTheHashOfWhatTheAgentRead(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "one\n")
	r, _ := e.apply(changes(ch("op", "write", "path", "a.txt", "content", "two\n")))
	if r.Success || !r.HasError(contract.InvalidArgument) || e.get("a.txt") != "one\n" {
		t.Fatalf("want INVALID_ARGUMENT and no change: %+v", r.Errors)
	}
	for _, want := range []string{"read", "must_not_exist"} {
		if !strings.Contains(r.Errors[0].Message, want) {
			t.Errorf("the message must say %q: %s", want, r.Errors[0].Message)
		}
	}
	r, _ = e.apply(changes(ch("op", "write", "path", "a.txt", "content", "two\n", "expected_sha256", sum("one\n"))))
	if !r.Success || e.get("a.txt") != "two\n" {
		t.Fatalf("a write with the hash must work: %+v", r.Errors)
	}
}

func TestWriteThatCreatesANewFileNeedsNoHash(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	r, _ := e.apply(changes(ch("op", "write", "path", "new.txt", "content", "x\n")))
	if !r.Success || e.get("new.txt") != "x\n" {
		t.Fatalf("got %+v", r.Errors)
	}
}

func TestPreviewShowsThatAnOverwriteWithoutHashWouldFail(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "one\n")
	r := e.c.Call("filesystem_preview_changes", changes(ch("op", "write", "path", "a.txt", "content", "two\n")))
	if !strings.Contains(string(r.Data), `"would_succeed":false`) || !strings.Contains(string(r.Data), string(contract.InvalidArgument)) {
		t.Fatalf("got %s", r.Data)
	}
}

func TestRetryOfAWriteAfterALostResponseReportsUnchanged(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "one\n")
	call := changes(ch("op", "write", "path", "a.txt", "content", "two\n", "expected_sha256", sum("one\n")))
	if r, _ := e.apply(call); !r.Success {
		t.Fatalf("first apply: %+v", r.Errors)
	}
	r, _ := e.apply(call)
	d := decode[noted](t, r)
	if !r.Success || len(d.Results) != 1 || d.Results[0].Change != "unchanged" || d.Results[0].Note == "" || e.get("a.txt") != "two\n" {
		t.Fatalf("want unchanged with a note: %+v %s", r.Errors, r.Data)
	}
}

func TestRetryOfAnEditAndOfAPatchReportsUnchanged(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "alpha\nbeta\ngamma\n")
	edit := changes(ch("op", "edit", "path", "a.txt", "edits", edits("beta", "BETA"), "expected_sha256", sum("alpha\nbeta\ngamma\n")))
	patch := changes(ch("op", "patch", "path", "a.txt", "patch", "@@ -1,3 +1,3 @@\n alpha\n BETA\n-gamma\n+GAMMA\n"))
	for i, call := range []map[string]any{edit, edit, patch, patch} {
		r, _ := e.apply(call)
		d := decode[noted](t, r)
		wantChange := map[bool]string{true: "modified", false: "unchanged"}[i%2 == 0]
		if !r.Success || d.Results[0].Change != wantChange || (wantChange == "unchanged" && d.Results[0].Note == "") {
			t.Fatalf("call %d: want %s: %+v %s", i, wantChange, r.Errors, r.Data)
		}
	}
	if got := e.get("a.txt"); got != "alpha\nBETA\nGAMMA\n" {
		t.Fatalf("got %q", got)
	}
}

func TestEditWhoseTextIsNowAbsentAndWhoseResultIsNotThereStillFails(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "something else\n")
	r, _ := e.apply(changes(ch("op", "edit", "path", "a.txt", "edits", edits("beta", "BETA"), "expected_sha256", sum("alpha beta\n"))))
	if r.Success || !r.HasError(contract.ConcurrentModification) || e.get("a.txt") != "something else\n" {
		t.Fatalf("want CONCURRENT_MODIFICATION: %+v", r.Errors)
	}
}

func TestEditIsNotUnchangedWhenAnotherWriterChangedTheTextTheEditMeantToRemove(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	orig := "if ok {\n  debug()\n  run()\n}\nrun()\n"
	other := "if ok {\n  trace()\n  run()\n}\nrun()\n"
	e.put("a.go", other)
	r, _ := e.apply(changes(ch("op", "edit", "path", "a.go", "expected_sha256", sum(orig),
		"edits", []any{map[string]any{"old_text": "  debug()\n  run()\n", "new_text": "  run()\n"}})))
	if r.Success || !r.HasError(contract.ConcurrentModification) || e.get("a.go") != other {
		t.Fatalf("want CONCURRENT_MODIFICATION and no change: %+v", r.Errors)
	}
}

func TestRetryIsUnchangedOnlyWhileTheFileIsStillWhatThatChangeProduced(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "alpha\nbeta\n")
	call := changes(ch("op", "edit", "path", "a.txt", "expected_sha256", sum("alpha\nbeta\n"), "edits", edits("beta", "BETA")))
	if r, _ := e.apply(call); !r.Success {
		t.Fatalf("first: %+v", r.Errors)
	}
	writeFile(filepath.Join(e.root, "a.txt"), "alpha\nBETA\nsomeone else\n")
	r, _ := e.apply(call)
	if r.Success || !r.HasError(contract.ConcurrentModification) {
		t.Fatalf("another writer changed the file after the change, so the retry fails: %+v", r.Errors)
	}
}
