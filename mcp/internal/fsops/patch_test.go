package fsops_test

import (
	"strings"
	"testing"

	"github.com/is-equal/nudge/mcp/internal/contract"
)

func patchOp(path, patch string) map[string]any {
	return changes(ch("op", "patch", "path", path, "patch", patch))
}

func TestPatchAppliesAHunkAtItsStatedLine(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "one\ntwo\nthree\nfour\n")
	r, _ := e.apply(patchOp("a.txt", "--- a/a.txt\n+++ b/a.txt\n@@ -2,2 +2,3 @@\n two\n+two and a half\n three\n"))
	if !r.Success || e.get("a.txt") != "one\ntwo\ntwo and a half\nthree\nfour\n" || len(r.Warnings) != 0 {
		t.Fatalf("got %q %+v %v", e.get("a.txt"), r.Errors, r.Warnings)
	}
}

func TestPatchFindsTheOneOtherPlaceWhereTheOldLinesMatchAndWarns(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "new first line\nnew second line\none\ntwo\nthree\n")
	r, _ := e.apply(patchOp("a.txt", "@@ -1,3 +1,3 @@\n one\n-two\n+TWO\n three\n"))
	if !r.Success || e.get("a.txt") != "new first line\nnew second line\none\nTWO\nthree\n" {
		t.Fatalf("got %q %+v", e.get("a.txt"), r.Errors)
	}
	if len(r.Warnings) != 1 || !strings.Contains(r.Warnings[0], "offset +2") {
		t.Fatalf("the offset must be a warning: %v", r.Warnings)
	}
}

func TestPatchFailsWhenTheOldLinesAreNotInTheFile(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "one\ntwo\n")
	r, _ := e.apply(patchOp("a.txt", "@@ -1,2 +1,2 @@\n one\n-zzz\n+yyy\n"))
	if r.Success || !r.HasError(contract.ContentMismatch) || e.get("a.txt") != "one\ntwo\n" {
		t.Fatalf("want CONTENT_MISMATCH: %+v", r.Errors)
	}
}

func TestPatchFailsWhenTheOldLinesMatchSeveralOtherPlaces(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "x\nsame\nx\nsame\nx\nsame\n")
	r, _ := e.apply(patchOp("a.txt", "@@ -1,1 +1,1 @@\n-same\n+other\n"))
	if r.Success || !r.HasError(contract.AmbiguousTarget) {
		t.Fatalf("want AMBIGUOUS_TARGET: %+v", r.Errors)
	}
}

func TestPatchAppliesSeveralHunksAfterLinesWereAdded(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "1\n2\n3\n4\n5\n6\n7\n8\n")
	r, _ := e.apply(patchOp("a.txt", "@@ -1,2 +1,3 @@\n 1\n+1.5\n 2\n@@ -7,2 +8,2 @@\n 7\n-8\n+eight\n"))
	if !r.Success || e.get("a.txt") != "1\n1.5\n2\n3\n4\n5\n6\n7\neight\n" || len(r.Warnings) != 0 {
		t.Fatalf("got %q %+v %v", e.get("a.txt"), r.Errors, r.Warnings)
	}
}

func TestPatchKeepsCRLFLineEndings(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "one\r\ntwo\r\n")
	r, _ := e.apply(patchOp("a.txt", "@@ -1,2 +1,3 @@\n one\n+new\n two\n"))
	if !r.Success || e.get("a.txt") != "one\r\nnew\r\ntwo\r\n" {
		t.Fatalf("got %q %+v", e.get("a.txt"), r.Errors)
	}
}

func TestPatchHandlesTheNoNewlineAtEndOfFileMarker(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "one\ntwo")
	r, _ := e.apply(patchOp("a.txt", "@@ -1,2 +1,2 @@\n one\n-two\n\\ No newline at end of file\n+TWO\n\\ No newline at end of file\n"))
	if !r.Success || e.get("a.txt") != "one\nTWO" {
		t.Fatalf("the file must still end without a newline: %q %+v", e.get("a.txt"), r.Errors)
	}
	r, _ = e.apply(patchOp("a.txt", "@@ -1,2 +1,2 @@\n one\n-TWO\n\\ No newline at end of file\n+TWO\n"))
	if !r.Success || e.get("a.txt") != "one\nTWO\n" {
		t.Fatalf("a patch may add the final newline: %q %+v", e.get("a.txt"), r.Errors)
	}
}

func TestPatchWithoutAHunkIsRejected(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "one\n")
	r, _ := e.apply(patchOp("a.txt", "just some text\n"))
	if r.Success || !r.HasError(contract.InvalidArgument) {
		t.Fatalf("want INVALID_ARGUMENT: %+v", r.Errors)
	}
}
