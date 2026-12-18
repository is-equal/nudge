package markdown

import (
	"reflect"
	"testing"
)

func TestParseReadsLinksHeadingsAndCode(t *testing.T) {
	src := "# Title `x`\n\nSee [a](a.md#part) and ![b](b.svg).\n\n```\n[no](code.md)\n```\n\n`[no](inline.md)`\n\n    [no](indented.md)\n\n## Next\n\n[c][ref]\n\n[ref]: c.md\n"
	p := Parse([]byte(src))
	wantLinks := []Link{{3, "a.md#part", false}, {3, "b.svg", true}, {15, "c.md", false}}
	if !reflect.DeepEqual(p.Links, wantLinks) {
		t.Errorf("links: got %v, want %v", p.Links, wantLinks)
	}
	wantHeadings := []Heading{{1, 1, "Title `x`"}, {13, 2, "Next"}}
	if !reflect.DeepEqual(p.Headings, wantHeadings) {
		t.Errorf("headings: got %v, want %v", p.Headings, wantHeadings)
	}
	if !p.Code[6] || !p.Code[11] || p.Code[3] {
		t.Errorf("code lines: got %v", p.Code)
	}
}

func TestAnEmptyHeadingHasNoText(t *testing.T) {
	if p := Parse([]byte("##\n")); len(p.Headings) != 1 || p.Headings[0].Text != "" {
		t.Fatalf("got %v", p.Headings)
	}
}
