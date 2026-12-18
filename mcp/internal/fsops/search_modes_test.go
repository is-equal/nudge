package fsops_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/is-equal/nudge/mcp/internal/contract"
)

func content(e *env, args map[string]any) searchData {
	args["output_mode"] = "content"
	d, _ := search(e, args)
	return d
}

func TestSearchFilesIsTheDefaultAndReturnsOnlyPaths(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "needle\nneedle\n")
	e.put("b/c.txt", "needle\n")
	e.put("d.txt", "other\n")
	r := e.c.Call("filesystem_search", map[string]any{"mode": "text", "query": "needle"})
	want := `"files":["a.txt","b/c.txt"]`
	if !strings.Contains(string(r.Data), want) || strings.Contains(string(r.Data), "line") || strings.Contains(string(r.Data), `"matches"`) {
		t.Fatalf("want %s and nothing about lines: %s", want, r.Data)
	}
}

func TestSearchCountGivesMatchingLinesPerFileAndATotal(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "x\nx\nx\n")
	e.put("b.txt", "x y x\n")
	e.put("c.txt", "none\n")
	d, _ := search(e, map[string]any{"mode": "text", "query": "x", "output_mode": "count"})
	if len(d.Counts) != 2 || d.Counts[0].Path != "a.txt" || d.Counts[0].Count != 3 || d.Counts[1].Path != "b.txt" || d.Counts[1].Count != 1 || d.Total != 4 {
		t.Fatalf("want a.txt 3, b.txt 1, total 4: %+v", d)
	}
}

func TestSearchContentReturnsPathLineAndText(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "one\r\ntwo needle\r\nthree\r\n")
	d := content(e, map[string]any{"mode": "regex", "query": `nee+dle$`})
	if len(d.Matches) != 1 || d.Matches[0].Line != 2 || d.Matches[0].Text != "two needle" || d.Matches[0].EndLine != 0 {
		t.Fatalf("%+v", d.Matches)
	}
}

func TestSearchContextMergesOverlappingRangesAndMarksTheMatchedLines(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var lines []string
	for i := 1; i <= 20; i++ {
		lines = append(lines, fmt.Sprintf("line%d", i))
	}
	lines[4], lines[6], lines[16] = "hit five", "hit seven", "hit seventeen"
	e.put("a.txt", strings.Join(lines, "\n")+"\n")
	d := content(e, map[string]any{"mode": "text", "query": "hit", "context": 2})
	if len(d.Matches) != 2 {
		t.Fatalf("hits 5 and 7 share a block, 17 has its own: %+v", d.Matches)
	}
	a, b := d.Matches[0], d.Matches[1]
	if a.Line != 3 || a.EndLine != 9 || fmt.Sprint(a.Matches) != "[5 7]" || !strings.HasPrefix(a.Text, "line3\nline4\nhit five\nline6\nhit seven\nline8\nline9") {
		t.Fatalf("first block: %+v", a)
	}
	if b.Line != 15 || b.EndLine != 19 || fmt.Sprint(b.Matches) != "[17]" || b.Text != "line15\nline16\nhit seventeen\nline18\nline19" {
		t.Fatalf("second block: %+v", b)
	}
}

func TestSearchContextStopsAtTheEdgesOfTheFileAndPagesByBlock(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "hit\nb\nc\nd\ne\nf\nhit\n")
	d := content(e, map[string]any{"mode": "text", "query": "hit", "context": 1, "max_results": 1})
	if len(d.Matches) != 1 || d.Matches[0].Line != 1 || d.Matches[0].EndLine != 2 || !d.Truncated || d.NextCursor == "" {
		t.Fatalf("first page: %+v", d)
	}
	d = content(e, map[string]any{"mode": "text", "query": "hit", "context": 1, "max_results": 1, "cursor": d.NextCursor})
	if len(d.Matches) != 1 || d.Matches[0].Line != 6 || d.Matches[0].EndLine != 7 || d.Matches[0].Text != "f\nhit" || d.Truncated {
		t.Fatalf("second page: %+v", d)
	}
}

func TestSearchContextNeedsContentModeAndExcludesMultiline(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, args := range []map[string]any{
		{"mode": "text", "query": "x", "context": 2},
		{"mode": "text", "query": "x", "context": 2, "output_mode": "content", "multiline": true},
		{"mode": "text", "query": "x", "context": 11, "output_mode": "content"},
	} {
		if r := e.c.Call("filesystem_search", args); r.Success || !(r.HasError(contract.InvalidArgument) || r.HasError(contract.InvalidArgument)) {
			t.Errorf("%v must be refused: %+v", args, r.Errors)
		}
	}
}

func TestSearchMultilineReportsStartAndEndLineAndCapsTheText(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.go", "package a\n\nfunc F() {\n\treturn\n}\n\nfunc G() {}\n")
	e.put("b.txt", "begin\n"+strings.Repeat("x", 800)+"\nend\n")
	d := content(e, map[string]any{"mode": "regex", "query": `(?s)func F\(\).*?\n}`, "multiline": true})
	if len(d.Matches) != 1 || d.Matches[0].Line != 3 || d.Matches[0].EndLine != 5 || d.Matches[0].Text != "func F() {\n\treturn\n}" {
		t.Fatalf("%+v", d.Matches)
	}
	d = content(e, map[string]any{"mode": "regex", "query": `begin\n.*\nend`, "multiline": true})
	if len(d.Matches) != 1 || d.Matches[0].Line != 1 || d.Matches[0].EndLine != 3 || len([]rune(d.Matches[0].Text)) != 500 {
		t.Fatalf("a long match is cut: %+v", d.Matches[0].EndLine)
	}
	d, _ = search(e, map[string]any{"mode": "text", "query": "package a\n\nfunc", "multiline": true})
	if !equal(d.Files, []string{"a.go"}) {
		t.Fatalf("a literal with a newline in multiline mode: %+v", d.Files)
	}
	d, _ = search(e, map[string]any{"mode": "text", "query": "package a\n\nfunc"})
	if len(d.Files) != 0 {
		t.Fatalf("without multiline no line holds a newline: %+v", d.Files)
	}
}

func TestSearchRegexWithALiteralPrefixAndWithoutOneFindTheSameLines(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "func Read(x)\nfunc Reader(y)\nxfunc Read(z)\nFUNC READ(w)\n")
	d := content(e, map[string]any{"mode": "regex", "query": `func Read\(`})
	if len(d.Matches) != 2 || d.Matches[0].Line != 1 || d.Matches[1].Line != 3 {
		t.Fatalf("prefix: %+v", d.Matches)
	}
	d = content(e, map[string]any{"mode": "regex", "query": `[fF]unc Read\(`})
	if len(d.Matches) != 2 {
		t.Fatalf("no prefix: %+v", d.Matches)
	}
	d = content(e, map[string]any{"mode": "regex", "query": `func read\(`, "case_sensitive": false})
	if len(d.Matches) != 3 {
		t.Fatalf("case folding: %+v", d.Matches)
	}
	d = content(e, map[string]any{"mode": "text", "query": "FUNC read", "case_sensitive": false})
	if len(d.Matches) != 4 {
		t.Fatalf("text folding: %+v", d.Matches)
	}
}

func TestSearchOrderAndCursorAreStableAcrossCallsWithManyFiles(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for i := 0; i < 150; i++ {
		e.put(fmt.Sprintf("d%02d/f%03d.txt", i%7, i), "pad\nneedle\n")
		e.put(fmt.Sprintf("d%02d/g%03d.txt", i%7, i), "nothing\n")
	}
	all := func() []string {
		var got []string
		cursor := ""
		for {
			args := map[string]any{"mode": "text", "query": "needle", "max_results": 11}
			if cursor != "" {
				args["cursor"] = cursor
			}
			d, _ := search(e, args)
			got = append(got, d.Files...)
			if !d.Truncated {
				return got
			}
			cursor = d.NextCursor
		}
	}
	first, second := all(), all()
	full, _ := search(e, map[string]any{"mode": "text", "query": "needle", "max_results": 1000})
	if len(first) != 150 || !equal(first, second) || !equal(first, full.Files) {
		t.Fatalf("pages must repeat and equal the full list: %d %d %d", len(first), len(second), len(full.Files))
	}
}

func TestSearchAndListFilterByAPathGlob(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, p := range []string{"src/a.ts", "src/deep/b.ts", "src/deep/c.js", "lib/d.ts", "e.ts", "cfg/x.json", "cfg/y.yaml", "cfg/z.toml"} {
		e.put(p, "needle\n")
	}
	cases := map[string][]string{
		"src/**/*.ts":       {"src/a.ts", "src/deep/b.ts"},
		"**/*.ts":           {"e.ts", "lib/d.ts", "src/a.ts", "src/deep/b.ts"},
		"*.ts":              {"e.ts", "lib/d.ts", "src/a.ts", "src/deep/b.ts"},
		"src/*.ts":          {"src/a.ts"},
		"cfg/*.{json,yaml}": {"cfg/x.json", "cfg/y.yaml"},
		"src/**":            {"src/a.ts", "src/deep/b.ts", "src/deep/c.js"},
	}
	for glob, want := range cases {
		d, _ := search(e, map[string]any{"mode": "text", "query": "needle", "glob": glob})
		if !equal(d.Files, want) {
			t.Errorf("search %q: want %v, got %v", glob, want, d.Files)
		}
		l := decode[listData](t, e.c.Call("filesystem_list_directory", map[string]any{"glob": glob, "depth": 5, "types": []any{"file"}}))
		if !equal(paths(l), want) {
			t.Errorf("list %q: want %v, got %v", glob, want, paths(l))
		}
	}
	d, _ := search(e, map[string]any{"mode": "text", "query": "needle", "glob": "src/**/*.ts", "extensions": []any{"js"}})
	if len(d.Files) != 0 {
		t.Fatalf("extensions and glob both apply: %v", d.Files)
	}
	if r := e.c.Call("filesystem_search", map[string]any{"mode": "text", "query": "x", "glob": "[a"}); r.Success || !r.HasError(contract.InvalidArgument) {
		t.Fatalf("a bad glob is INVALID_ARGUMENT: %+v", r.Errors)
	}
}

func TestSortByModifiedPutsTheNewestFirstAndAddsTheTimeOnlyThen(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	base := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for i, n := range []string{"a.txt", "b.txt", "c.txt"} {
		p := e.put(n, "needle\n")
		// b is the newest, then c, then a.
		at := base.Add(time.Duration([]int{0, 20, 10}[i]) * time.Hour)
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
	}
	plain := e.c.Call("filesystem_list_directory", map[string]any{})
	if strings.Contains(string(plain.Data), "modified") {
		t.Fatalf("the default listing carries no time: %s", plain.Data)
	}
	l := decode[struct {
		Entries []struct{ Path, Modified string } `json:"entries"`
	}](t, e.c.Call("filesystem_list_directory", map[string]any{"sort": "modified"}))
	if len(l.Entries) != 3 || l.Entries[0].Path != "b.txt" || l.Entries[1].Path != "c.txt" || l.Entries[2].Path != "a.txt" || l.Entries[0].Modified != "2026-01-02T23:04:05Z" {
		t.Fatalf("list: %+v", l.Entries)
	}
	r := e.c.Call("filesystem_search", map[string]any{"mode": "text", "query": "needle", "sort": "modified"})
	fm := decode[struct {
		Files    []string `json:"files"`
		Modified []string `json:"modified"`
	}](t, r)
	if !equal(fm.Files, []string{"b.txt", "c.txt", "a.txt"}) || !equal(fm.Modified, []string{"2026-01-02T23:04:05Z", "2026-01-02T13:04:05Z", "2026-01-02T03:04:05Z"}) {
		t.Fatalf("files stays a list of strings, with a parallel modified list: %s", r.Data)
	}
	d := content(e, map[string]any{"mode": "text", "query": "needle", "sort": "modified"})
	if len(d.Matches) != 3 || d.Matches[0].Path != "b.txt" || d.Matches[0].Modified == "" {
		t.Fatalf("content mode: %+v", d.Matches)
	}
	if strings.Contains(string(e.c.Call("filesystem_search", map[string]any{"mode": "text", "query": "needle"}).Data), "modified") {
		t.Fatal("the default search carries no time")
	}
	// A page of a time-sorted list continues where the last one ended.
	p1 := decode[listData](t, e.c.Call("filesystem_list_directory", map[string]any{"sort": "modified", "limit": 2}))
	p2 := decode[listData](t, e.c.Call("filesystem_list_directory", map[string]any{"sort": "modified", "limit": 2, "cursor": p1.NextCursor}))
	if !equal(append(paths(p1), paths(p2)...), []string{"b.txt", "c.txt", "a.txt"}) {
		t.Fatalf("pages: %v %v", paths(p1), paths(p2))
	}
}

func TestReadFilesNumbersLinesWithATabAndCountsThePrefixInItsLimits(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "alpha\nbeta\ngamma\n")
	d, _ := read(e, ch("path", "a.txt"))
	if d.Files[0].Content != "alpha\nbeta\ngamma\n" {
		t.Fatalf("the default has no numbers: %q", d.Files[0].Content)
	}
	r := e.c.Call("filesystem_read_files", map[string]any{"items": []any{ch("path", "a.txt", "start_line", 2)}, "line_numbers": true})
	var out struct {
		Files []struct {
			Content   string `json:"content"`
			Truncated bool   `json:"truncated"`
		} `json:"files"`
	}
	r.DataInto(t, &out)
	if out.Files[0].Content != "2\tbeta\n3\tgamma\n" {
		t.Fatalf("got %q", out.Files[0].Content)
	}
	// "1\talpha\n" is 8 bytes and "2\tbeta\n" is 7: with the prefix the third line no longer fits in 20.
	r = e.c.Call("filesystem_read_files", map[string]any{"items": []any{ch("path", "a.txt")}, "line_numbers": true, "max_bytes_per_file": 20})
	r.DataInto(t, &out)
	if out.Files[0].Content != "1\talpha\n2\tbeta\n" || !out.Files[0].Truncated {
		t.Fatalf("the prefix counts toward the limit: %q %v", out.Files[0].Content, out.Files[0].Truncated)
	}
}

func TestNameSearchSkipsNothingItShouldAndReportsFilesNotMatches(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a/x.go", "")
	e.put("b/x.go", "")
	if err := os.MkdirAll(filepath.Join(e.root, "c"), 0o755); err != nil {
		t.Fatal(err)
	}
	r := e.c.Call("filesystem_search", map[string]any{"mode": "name", "query": "x.go"})
	if !strings.Contains(string(r.Data), `"files":["a/x.go","b/x.go"]`) {
		t.Fatalf("%s", r.Data)
	}
}

func TestContextBlocksNeverStallThePagination(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		e    *env
		line string
		n    int
	}{
		"a long run of matching lines":       {newEnv(t), "needle %d", 10000},
		"lines that overflow a small budget": {newEnv(t, withConfig(func(c *contract.Config) { c.MaxResponseBytes = 4096 })), "needle %d " + strings.Repeat("y", 180), 90},
	}
	for name, c := range cases {
		var sb strings.Builder
		for i := 1; i <= c.n; i++ {
			fmt.Fprintf(&sb, c.line+"\n", i)
		}
		c.e.put("a.txt", sb.String())
		cursor, covered := "", map[int]bool{}
		for page := 0; ; page++ {
			args := map[string]any{"mode": "text", "query": "needle", "output_mode": "content", "context": 1, "max_results": 1000}
			if cursor != "" {
				args["cursor"] = cursor
			}
			d, _ := search(c.e, args)
			if len(d.Matches) == 0 || (cursor != "" && d.NextCursor == cursor) || page > 20000 {
				t.Fatalf("%s: page %d makes no progress: %d matches, cursor %q -> %q", name, page, len(d.Matches), cursor, d.NextCursor)
			}
			for _, m := range d.Matches {
				for _, l := range m.Matches {
					covered[l] = true
				}
			}
			if !d.Truncated {
				break
			}
			cursor = d.NextCursor
		}
		if name == "a long run of matching lines" && len(covered) != c.n {
			t.Errorf("%s: every matching line is in some block: %d of %d", name, len(covered), c.n)
		}
	}
}

func TestAnchoredGlobMatchesOnlyAtTheBase(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.go", "needle\n")
	e.put("sub/b.go", "needle\n")
	for _, g := range []string{"/*.go", "./*.go"} {
		d, _ := search(e, map[string]any{"mode": "text", "query": "needle", "glob": g})
		if !equal(d.Files, []string{"a.go"}) {
			t.Errorf("%s: %v", g, d.Files)
		}
	}
	d, _ := search(e, map[string]any{"mode": "text", "query": "needle", "glob": "*.go"})
	if len(d.Files) != 2 {
		t.Fatalf("an unanchored glob still matches at any depth: %v", d.Files)
	}
}

func TestMultilineTreatsCRLFAsLineEndsAndDropsTheCarriageReturn(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "one\r\ntwo\r\nfour\r\n")
	d := content(e, map[string]any{"mode": "regex", "query": `(?m)^two\r?\nfour$`, "multiline": true})
	if len(d.Matches) != 1 || d.Matches[0].Text != "two\nfour" || d.Matches[0].Line != 2 || d.Matches[0].EndLine != 3 {
		t.Fatalf("%+v", d.Matches)
	}
	d = content(e, map[string]any{"mode": "regex", "query": `(?m)^two$`, "multiline": true})
	if len(d.Matches) != 1 || d.Matches[0].Text != "two" {
		t.Fatalf("$ before CRLF: %+v", d.Matches)
	}
}

func TestMultilineCountCountsMatches(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "a\nb\na\nb\na\n")
	d, _ := search(e, map[string]any{"mode": "regex", "query": `a\nb`, "multiline": true, "output_mode": "count"})
	if len(d.Counts) != 1 || d.Counts[0].Count != 2 || d.Total != 2 {
		t.Fatalf("%+v", d)
	}
}

func TestTheSearchDescriptionNoLongerPromisesPathOrderAlways(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, tl := range e.c.Tools() {
		if tl.Name == "filesystem_search" && !strings.Contains(tl.Description, "newest first with sort modified") {
			t.Fatalf("%s", tl.Description)
		}
	}
}

func TestAPageThatCannotHoldOneEntryFailsInsteadOfStallingTheCursor(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withConfig(func(c *contract.Config) { c.MaxResponseBytes = 4096 }))
	long := strings.Repeat("<", 200)
	e.put(long+"/"+long+"/f.txt", "needle\n")
	for name, args := range map[string]map[string]any{
		"files": {"mode": "text", "query": "needle"},
		"count": {"mode": "text", "query": "needle", "output_mode": "count"},
	} {
		if r := e.c.Call("filesystem_search", args); r.Success || !r.HasError(contract.ResponseTooLarge) || !strings.Contains(r.Errors[0].Message, "--max-response-bytes") {
			t.Errorf("%s: want RESPONSE_TOO_LARGE naming the limit: %+v", name, r.Errors)
		}
	}
	if r := e.c.Call("filesystem_list_directory", map[string]any{"depth": 3, "types": []any{"file"}}); r.Success || !r.HasError(contract.ResponseTooLarge) {
		t.Errorf("list: %+v %s", r.Errors, r.Data)
	}
}

func TestTheTimesOfASortedFileListCountTowardTheBudget(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withConfig(func(c *contract.Config) { c.MaxResponseBytes = 4096 }))
	for i := 0; i < 400; i++ {
		e.put(fmt.Sprintf("f%03d.txt", i), "needle\n")
	}
	r := e.c.Call("filesystem_search", map[string]any{"mode": "text", "query": "needle", "sort": "modified", "max_results": 1000})
	var d searchData
	r.DataInto(t, &d)
	if !r.Success || !d.Truncated || len(d.Files) == 0 || len(r.Data) > 4096 {
		t.Fatalf("the page must stop at the budget: success=%v truncated=%v files=%d bytes=%d %+v", r.Success, d.Truncated, len(d.Files), len(r.Data), r.Errors)
	}
}
