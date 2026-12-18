package fsops_test

import (
	"runtime"
	"strings"
	"testing"

	"github.com/is-equal/nudge/mcp/internal/contract"
	"github.com/is-equal/nudge/mcp/internal/fsops"
)

func TestLimitMessagesNameTheLimitItsValueAndTheFlag(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withOptions(fsops.Options{MaxBatch: 2, MaxFileBytes: 10}))
	e.put("big.txt", strings.Repeat("x", 50))
	check := func(name string, r interface {
		HasError(contract.Code) bool
	}, msg string, want ...string) {
		t.Helper()
		if !r.HasError(contract.LimitExceeded) {
			t.Fatalf("%s: want LIMIT_EXCEEDED, got %q", name, msg)
		}
		for _, w := range want {
			if !strings.Contains(msg, w) {
				t.Errorf("%s: the message must contain %q: %s", name, w, msg)
			}
		}
	}
	r, _ := e.apply(changes(ch("op", "mkdir", "path", "a"), ch("op", "mkdir", "path", "b"), ch("op", "mkdir", "path", "c")))
	check("batch", r, r.Errors[0].Message, "--max-batch", "3", "2", "split")

	r, _ = e.apply(changes(ch("op", "write", "path", "n.txt", "content", strings.Repeat("y", 20))))
	check("write size", r, r.Errors[0].Message, "--max-file-bytes", "20", "10")

	r = e.c.Call("filesystem_read_files", map[string]any{"items": []any{map[string]any{"path": "big.txt"}}})
	check("read size", r, r.Errors[0].Message, "--max-file-bytes", "50", "10", "start_line")

	r, _ = e.apply(changes(ch("op", "edit", "path", "big.txt", "edits", edits("x", "z", true))))
	check("edit target size", r, r.Errors[0].Message, "--max-file-bytes")
}

func TestPartlyAppliedBatchOverTheResponseCapKeepsItsErrorsAndSaysNothingFailed(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withConfig(func(c *contract.Config) { c.MaxResponseBytes = 4096 }))
	var cs []map[string]any
	for i := 0; i < 40; i++ {
		cs = append(cs, ch("op", "write", "path", "dir_with_a_fairly_long_name/file_number_"+strings.Repeat("x", 30)+string(rune('A'+i%26))+string(rune('a'+i/26))+".txt", "content", "x"))
	}
	cs = append(cs, ch("op", "edit", "path", "missing.txt", "edits", edits("a", "b")))
	args := changes(cs...)
	args["mode"] = "independent"
	r := e.c.Call("filesystem_apply_changes", args)
	if r.Success || !r.HasError(contract.ResourceNotFound) || r.HasError(contract.ResponseTooLarge) {
		t.Fatalf("the handler's errors stay and RESPONSE_TOO_LARGE is no error: %+v", r.Errors)
	}
	if len(r.Warnings) != 1 || !strings.Contains(r.Warnings[0], "RESPONSE_TOO_LARGE") || strings.Contains(r.Warnings[0], "failed") {
		t.Fatalf("one warning that does not say the operation failed: %q", r.Warnings)
	}
	var d struct {
		BackupID string `json:"backup_id"`
		Results  []struct {
			Index     int    `json:"index"`
			Success   bool   `json:"success"`
			ErrorCode string `json:"error_code"`
		} `json:"results"`
	}
	r.DataInto(t, &d)
	if d.BackupID == "" || len(d.Results) != 41 || !d.Results[0].Success || d.Results[40].Success || d.Results[40].ErrorCode != "RESOURCE_NOT_FOUND" || d.Results[40].Index != 40 {
		t.Fatalf("data keeps the backup id and the result of each change: %s", r.Data)
	}
}

func TestSearchAndDiffStayInsideTheResponseLimitWhenTheTextNeedsEscaping(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withConfig(func(c *contract.Config) { c.MaxResponseBytes = 8192 }))
	line := strings.Repeat("<", 150)
	e.put("a.txt", strings.Repeat(line+"\n", 200))
	e.put("b.txt", strings.Repeat(line+"x\n", 200))
	s := e.c.Call("filesystem_search", map[string]any{"mode": "text", "query": "<<", "max_results": 1000, "output_mode": "content"})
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

func allocated(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

func TestReplaceAllThatWouldPassTheFileLimitIsRefusedBeforeItAllocatesTheResult(t *testing.T) {
	e := newEnv(t)
	e.put("big.txt", strings.Repeat("a", 64<<10))
	probe := changes(ch("op", "edit", "path", "big.txt", "edits", edits("a", strings.Repeat("b", 4<<10), true)))
	var r struct{ conflicts string }
	bytes := allocated(func() {
		p := e.c.Call("filesystem_preview_changes", probe)
		r.conflicts = string(p.Data)
	})
	if !strings.Contains(r.conflicts, string(contract.LimitExceeded)) {
		t.Fatalf("the preview must show LIMIT_EXCEEDED: %s", r.conflicts)
	}
	if bytes > 64<<20 {
		t.Fatalf("the refusal allocated %d MiB; it must check the size before it builds the result", bytes>>20)
	}
	r2, _ := e.apply(probe)
	if r2.Success || !r2.HasError(contract.LimitExceeded) || e.get("big.txt") != strings.Repeat("a", 64<<10) {
		t.Fatalf("apply: want LIMIT_EXCEEDED and an unchanged file: %+v", r2.Errors)
	}
}

func TestReplaceAllThatFitsTheLimitStillWorks(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", strings.Repeat("a", 100))
	r, _ := e.apply(changes(ch("op", "edit", "path", "a.txt", "edits", edits("a", "bb", true))))
	if !r.Success || e.get("a.txt") != strings.Repeat("b", 200) {
		t.Fatalf("%+v", r.Errors)
	}
}

func TestSeveralGrowingEditsAreCheckedAfterEachStep(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withOptions(fsops.Options{MaxFileBytes: 1000}))
	e.put("a.txt", strings.Repeat("a", 400))
	step := edits("a", "bb", true)
	r, _ := e.apply(changes(ch("op", "edit", "path", "a.txt", "edits", append(step, edits("b", "cc", true)...))))
	if r.Success || !r.HasError(contract.LimitExceeded) || e.get("a.txt") != strings.Repeat("a", 400) {
		t.Fatalf("want LIMIT_EXCEEDED and an unchanged file: %+v", r.Errors)
	}
}

func TestNewTextOverTheFileLimitIsRefused(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withOptions(fsops.Options{MaxFileBytes: 1000}))
	e.put("a.txt", "x")
	r, _ := e.apply(changes(ch("op", "edit", "path", "a.txt", "edits", edits("x", strings.Repeat("y", 2000)))))
	if r.Success || !r.HasError(contract.LimitExceeded) || e.get("a.txt") != "x" {
		t.Fatalf("want LIMIT_EXCEEDED: %+v", r.Errors)
	}
	p := e.c.Call("filesystem_preview_changes", changes(ch("op", "edit", "path", "a.txt", "edits", edits("x", strings.Repeat("y", 2000)))))
	if !strings.Contains(string(p.Data), string(contract.LimitExceeded)) && !p.HasError(contract.LimitExceeded) {
		t.Fatalf("the preview must refuse it too: %s %+v", p.Data, p.Errors)
	}
}

func TestDiffOfDirectoriesStopsAtTheHashingLimit(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withOptions(fsops.Options{MaxFileBytes: 1000})) // the hashing limit is 64 times this
	for _, n := range []string{"a", "b", "c"} {
		e.put("l/"+n, strings.Repeat("1", 30000))
		e.put("r/"+n, strings.Repeat("2", 30000))
	}
	r := e.c.Call("filesystem_diff", map[string]any{"left": "l", "right": "r"})
	if r.Success || !r.HasError(contract.LimitExceeded) {
		t.Fatalf("want LIMIT_EXCEEDED: %+v %s", r.Errors, r.Data)
	}
}

func TestDiffOfDirectoriesWithinTheHashingLimitStillWorks(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withOptions(fsops.Options{MaxFileBytes: 1000}))
	e.put("l/a", strings.Repeat("1", 20000))
	e.put("r/a", strings.Repeat("2", 20000))
	e.put("l/same", "s")
	e.put("r/same", "s")
	r := e.c.Call("filesystem_diff", map[string]any{"left": "l", "right": "r", "detail": "files"})
	var d struct {
		Changed []string `json:"changed"`
	}
	r.DataInto(t, &d)
	if !r.Success || len(d.Changed) != 1 || d.Changed[0] != "a" {
		t.Fatalf("%+v %s", r.Errors, r.Data)
	}
}

func TestMetadataSha256StopsAtTheHashingLimitAndKeepsEarlierItems(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withOptions(fsops.Options{MaxFileBytes: 1000}))
	paths := []any{}
	for _, n := range []string{"a", "b", "c"} {
		e.put(n, strings.Repeat(n, 30000))
		paths = append(paths, n)
	}
	r := e.c.Call("filesystem_get_metadata", map[string]any{"paths": paths, "include_sha256": true})
	var d struct {
		Items []struct {
			Path   string              `json:"path"`
			SHA256 string              `json:"sha256"`
			Error  *contract.ItemError `json:"error"`
		} `json:"items"`
	}
	r.DataInto(t, &d)
	if r.Success || len(d.Items) != 3 || d.Items[0].SHA256 != sum(strings.Repeat("a", 30000)) || d.Items[1].SHA256 != sum(strings.Repeat("b", 30000)) {
		t.Fatalf("the first two items fit the limit: %+v", d.Items)
	}
	if d.Items[2].Error == nil || d.Items[2].Error.Code != contract.LimitExceeded || !r.HasError(contract.LimitExceeded) {
		t.Fatalf("the third item must fail with LIMIT_EXCEEDED: %+v", d.Items[2])
	}
}

func TestAppliedBatchWithAHugeResponseStaysASuccessAndKeepsTheBackupID(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withConfig(func(c *contract.Config) { c.MaxResponseBytes = 4096 }))
	var list []map[string]any
	for i := 0; i < 60; i++ {
		list = append(list, ch("op", "write", "path", "dir/file-with-a-long-name-"+strings.Repeat("x", 30)+string(rune('a'+i%26))+string(rune('a'+i/26)), "content", "c"))
	}
	r, d := e.apply(changes(list...))
	if !r.Success || r.IsError || len(r.Errors) != 0 || !strings.HasPrefix(r.OperationID, "op_") {
		t.Fatalf("the writes happened, so the call is a success: %+v", r.Errors)
	}
	if d.BackupID == "" || len(r.Warnings) != 1 || !strings.Contains(r.Warnings[0], "RESPONSE_TOO_LARGE") {
		t.Fatalf("want the backup id and one RESPONSE_TOO_LARGE warning: %s %v", r.Data, r.Warnings)
	}
	if !e.exists("dir/file-with-a-long-name-" + strings.Repeat("x", 30) + "aa") {
		t.Fatal("the files must be written")
	}
}
