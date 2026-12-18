package fsops_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/is-equal/nudge/mcp/internal/contract"
)

func TestMovingADirectoryOntoItsAncestorWrittenWithAnotherCaseIsRefused(t *testing.T) {
	e := newEnv(t, withConfig(allowDestructive))
	e.put("Up/sub/a.txt", "A")
	e.put("Up/b.txt", "B")
	if _, err := os.Stat(filepath.Join(e.root, "up")); err != nil {
		t.Skip("the disk is case-sensitive")
	}
	r, _ := e.apply(changes(ch("op", "move", "path", "up/sub", "to", "Up", "overwrite", true)))
	if r.Success || !r.HasError(contract.InvalidArgument) || e.get("Up/sub/a.txt") != "A" || e.get("Up/b.txt") != "B" {
		t.Fatalf("want INVALID_ARGUMENT and no change: %+v", r.Errors)
	}
}

func TestCopyKeepsTheLinkTextAndWarnsWhenItNowLeavesTheRoot(t *testing.T) {
	e := newEnv(t)
	e.put("a/b/f.txt", "F")
	e.put("x", "X")
	e.link("a/b/link", "../../x")
	args := changes(ch("op", "copy", "path", "a/b", "to", "b2", "recursive", true))
	p := e.c.Call("filesystem_preview_changes", args)
	if !strings.Contains(string(p.Data), "outside the root") {
		t.Fatalf("the preview must name the risk: %s", p.Data)
	}
	r, _ := e.apply(args)
	target, err := os.Readlink(filepath.Join(e.root, "b2", "link"))
	if !r.Success || err != nil || target != "../../x" {
		t.Fatalf("the link text must be kept: %q %v %+v", target, err, r.Errors)
	}
	if len(r.Warnings) == 0 || !strings.Contains(strings.Join(r.Warnings, " "), "b2/link") {
		t.Fatalf("want a warning that names the link: %v", r.Warnings)
	}
}

func TestReplacingAFileWithADirectoryInOneBatchWorksAndRollsBack(t *testing.T) {
	e := newEnv(t)
	e.put("a", "file")
	before := snapshot(t, e.root)
	r, _ := e.apply(changes(ch("op", "delete", "path", "a"), ch("op", "mkdir", "path", "a/b")))
	if !r.Success || !e.exists("a/b") {
		t.Fatalf("a valid plan must not fail in the backup: %+v", r.Errors)
	}
	e.put("z.txt", "z")
	os.RemoveAll(filepath.Join(e.root, "a"))
	e.put("a", "file")
	before = snapshot(t, e.root)
	r, d := e.apply(changes(ch("op", "delete", "path", "a"), ch("op", "mkdir", "path", "a/b"), ch("op", "move", "path", "missing", "to", "m")))
	if r.Success || !d.RolledBack || snapshot(t, e.root) != before {
		t.Fatalf("the rollback must bring the file back: %+v %+v", r.Errors, d)
	}
}

func TestReadAtTheSmallestResponseLimitReturnsATruncatedItemNotAnError(t *testing.T) {
	e := newEnv(t, withConfig(func(c *contract.Config) { c.MaxResponseBytes = 4096 }))
	e.put("big.txt", strings.Repeat(`<<<<"""" tag & more`+"\t\n", 5000))
	r := e.c.Call("filesystem_read_files", map[string]any{"items": []any{ch("path", "big.txt")}, "max_bytes_per_file": 60000})
	d := decode[readData](t, r)
	if r.HasError(contract.ResponseTooLarge) || len(d.Files) != 1 || !d.Files[0].Truncated || d.Files[0].Content == "" {
		t.Fatalf("want a truncated item: %+v %s", r.Errors, r.Data[:min(len(r.Data), 100)])
	}
}

func TestSearchAndDiffStayInsideTheResponseLimitWhenTheTextNeedsEscaping(t *testing.T) {
	e := newEnv(t, withConfig(func(c *contract.Config) { c.MaxResponseBytes = 8192 }))
	line := strings.Repeat("<", 150)
	e.put("a.txt", strings.Repeat(line+"\n", 200))
	e.put("b.txt", strings.Repeat(line+"x\n", 200))
	s := e.c.Call("filesystem_search", map[string]any{"mode": "text", "query": "<<", "max_results": 1000})
	if s.HasError(contract.ResponseTooLarge) || !decode[searchData](t, s).Truncated {
		t.Fatalf("search must stop at the budget: %+v", s.Errors)
	}
	d := e.c.Call("filesystem_diff", map[string]any{"left": "a.txt", "right": "b.txt", "detail": "patch", "max_bytes": 60000})
	var dd struct {
		Truncated bool `json:"truncated"`
	}
	d.DataInto(t, &dd)
	if !d.Success || !dd.Truncated {
		t.Fatalf("diff must stop at the budget and say truncated: %+v %s", d.Errors, d.Data[:min(len(d.Data), 100)])
	}
	p := e.c.Call("filesystem_preview_changes", map[string]any{"detail": "diff", "changes": []any{ch("op", "write", "path", "a.txt", "content", strings.Repeat(line+"y\n", 200), "expected_sha256", sum(e.get("a.txt")))}})
	if !p.Success || !strings.Contains(string(p.Data), `"diff_truncated":true`) {
		t.Fatalf("preview diff must stop at the budget and say diff_truncated: %+v %s", p.Errors, p.Data[:min(len(p.Data), 100)])
	}
}
