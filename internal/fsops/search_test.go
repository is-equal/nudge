package fsops_test

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/is-equal/nudge/internal/contract"
)

type searchData struct {
	Files  []string `json:"files"`
	Counts []struct {
		Path  string `json:"path"`
		Count int    `json:"count"`
	} `json:"counts"`
	Total   int    `json:"total"`
	Ignore  string `json:"ignore"`
	Matches []struct {
		Path     string `json:"path"`
		Line     int    `json:"line"`
		Text     string `json:"text"`
		EndLine  int    `json:"end_line"`
		Matches  []int  `json:"matches"`
		Modified string `json:"modified"`
	} `json:"matches"`
	FilesScanned int    `json:"files_scanned"`
	Skipped      int    `json:"skipped"`
	Truncated    bool   `json:"truncated"`
	NextCursor   string `json:"next_cursor"`
}

func search(e *env, args map[string]any) (searchData, bool) {
	r := e.c.Call("filesystem_search", args)
	return decode[searchData](e.t, r), r.Success
}

func TestSearchByNameMatchesAGlobOrAPartOfTheName(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a/main.go", "x")
	e.put("a/main_test.go", "x")
	e.put("b/readme.md", "x")
	d, _ := search(e, map[string]any{"mode": "name", "query": "*_test.go"})
	if !equal(d.Files, []string{"a/main_test.go"}) {
		t.Fatalf("glob: %+v", d.Files)
	}
	d, _ = search(e, map[string]any{"mode": "name", "query": "MAIN", "case_sensitive": false, "extensions": []any{"go"}})
	if len(d.Files) != 2 {
		t.Fatalf("substring: %+v", d.Files)
	}
}

func TestSearchByTextAndRegexReturnPathLineAndShortenedText(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("a.txt", "first\nneedle here\nlast\n")
	e.put("b.txt", "Needle\nvalue 42\n")
	d, _ := search(e, map[string]any{"mode": "text", "query": "needle", "output_mode": "content"})
	if len(d.Matches) != 1 || d.Matches[0].Path != "a.txt" || d.Matches[0].Line != 2 || d.Matches[0].Text != "needle here" {
		t.Fatalf("text: %+v", d.Matches)
	}
	d, _ = search(e, map[string]any{"mode": "regex", "query": `value \d+`, "output_mode": "content"})
	if len(d.Matches) != 1 || d.Matches[0].Path != "b.txt" || d.Matches[0].Line != 2 {
		t.Fatalf("regex: %+v", d.Matches)
	}
	e.put("long.txt", "needle"+string(make([]byte, 0))+repeat("y", 500))
	d, _ = search(e, map[string]any{"mode": "text", "query": "needle", "path": ".", "extensions": []any{"txt"}, "case_sensitive": true, "output_mode": "content"})
	long := 0
	for _, m := range d.Matches {
		if m.Path == "long.txt" {
			long++
			if len(m.Text) != 200 {
				t.Fatalf("the line must be cut to 200 characters: %d", len(m.Text))
			}
		}
	}
	if long != 1 {
		t.Fatalf("long.txt must match once: %+v", d.Matches)
	}
}

func TestSearchCutsALongLineAroundItsMatchAndLineLengthReturnsMore(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	line := repeat("a", 1000) + " the rule says: never push " + repeat("b", 1000)
	e.put("rules.md", "short\n"+line+"\n")
	d, _ := search(e, map[string]any{"mode": "text", "query": "the rule", "output_mode": "content"})
	if len(d.Matches) != 1 || !strings.HasPrefix(d.Matches[0].Text, "…") || !strings.Contains(d.Matches[0].Text, "the rule says: never push") ||
		utf8.RuneCountInString(d.Matches[0].Text) != 200 {
		t.Fatalf("a cut line must hold its match and what follows, in 200 characters: %+v", d.Matches)
	}
	d, _ = search(e, map[string]any{"mode": "text", "query": "the rule", "output_mode": "content", "line_length": 4096})
	if len(d.Matches) != 1 || d.Matches[0].Text != line {
		t.Fatalf("line_length 4096 must return the whole line: %+v", d.Matches)
	}
	d, _ = search(e, map[string]any{"mode": "text", "query": "the rule", "output_mode": "content", "context": 1, "line_length": 50})
	if len(d.Matches) != 1 || !strings.HasPrefix(d.Matches[0].Text, "short\n…") || !strings.Contains(d.Matches[0].Text, "the rule says: never push") {
		t.Fatalf("a block cuts each line around its match too: %+v", d.Matches)
	}
	if _, ok := search(e, map[string]any{"mode": "text", "query": "the rule", "line_length": 500}); ok {
		t.Fatal("line_length without output_mode content must fail")
	}
}

func repeat(s string, n int) string {
	out := ""
	for i := 0; i < n; i++ {
		out += s
	}
	return out
}

func TestSearchSkipsBinaryFilesAndCountsThem(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put("bin.dat", "needle\x00binary")
	e.put("a.txt", "needle")
	d, _ := search(e, map[string]any{"mode": "text", "query": "needle"})
	if !equal(d.Files, []string{"a.txt"}) || d.Skipped != 1 || d.FilesScanned != 1 {
		t.Fatalf("want one match and one skipped file: %+v", d)
	}
}

func TestSearchPagesWithACursorInAStableOrder(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, n := range []string{"a", "b", "c", "d", "e"} {
		e.put(n+".txt", "hit\n")
	}
	var got []string
	cursor := ""
	for i := 0; i < 5; i++ {
		args := map[string]any{"mode": "text", "query": "hit", "max_results": 2, "output_mode": "content"}
		if cursor != "" {
			args["cursor"] = cursor
		}
		d, _ := search(e, args)
		for _, m := range d.Matches {
			got = append(got, m.Path)
		}
		if !d.Truncated {
			break
		}
		cursor = d.NextCursor
	}
	if want := []string{"a.txt", "b.txt", "c.txt", "d.txt", "e.txt"}; !equal(got, want) {
		t.Fatalf("want %v, got %v", want, got)
	}
}

func TestSearchRejectsABadRegularExpression(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	r := e.c.Call("filesystem_search", map[string]any{"mode": "regex", "query": "(unclosed"})
	if r.Success || !r.HasError(contract.InvalidArgument) {
		t.Fatalf("want INVALID_ARGUMENT: %+v", r.Errors)
	}
}
