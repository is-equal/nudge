package fsops

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/is-equal/nudge/internal/contract"
)

var (
	// atxHeading is a Markdown heading line: up to three spaces, one to six #, and the title.
	atxHeading = regexp.MustCompile(`^ {0,3}(#{1,6})[ \t]+(.*?)[ \t]*#*[ \t]*$`)
	// listItem is the first line of a numbered list item that is not nested.
	listItem = regexp.MustCompile(`^(\d+)[.)][ \t]`)
)

type sectionHeading struct {
	line, level int
	title       string
}

// maxNamedHeadings bounds the headings that an error names.
const maxNamedHeadings = 20

// findSection returns the lines, counted from 1 and both included, of a part of a Markdown text:
// the section under a heading, up to the next heading of the same or a higher level, or a
// numbered list item with its paragraphs and sublists, or that item inside that section. title is
// the heading as the text has it. A caller that guesses the line range of a section can read too
// little and conclude that the rest does not exist, so the server finds the end.
func findSection(text, heading string, item int) (start, end int, title string, err *contract.Error) {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	code := fencedLines(lines)
	var headings []sectionHeading
	isHeading := map[int]bool{}
	for i, l := range lines {
		if m := atxHeading.FindStringSubmatch(l); m != nil && !code[i] {
			headings = append(headings, sectionHeading{line: i + 1, level: len(m[1]), title: m[2]})
			isHeading[i] = true
		}
	}
	start, end = 1, len(lines)
	if heading != "" {
		h, next, e := matchHeading(headings, heading)
		if e != nil {
			return 0, 0, "", e
		}
		start, title = h.line, h.title
		if next > 0 {
			end = next - 1
		}
	}
	if item > 0 {
		var found []int
		for i := start - 1; i < end; i++ {
			if m := listItem.FindStringSubmatch(lines[i]); m != nil && !code[i] && m[1] == strconv.Itoa(item) {
				found = append(found, i+1)
			}
		}
		where := "the file"
		if heading != "" {
			where = fmt.Sprintf("the section %q", title)
		}
		switch {
		case len(found) == 0:
			return 0, 0, "", contract.Errorf(contract.ResourceNotFound, "%s has no list item %d that starts a line", where, item)
		case len(found) > 1:
			return 0, 0, "", contract.Errorf(contract.InvalidArgument, "%s has %d list items with the number %d, at the lines %s; pass heading for the section of one, or start_line and end_line",
				where, len(found), item, joinInts(found))
		}
		start = found[0]
		end = itemEnd(lines, code, isHeading, start, end)
	}
	for end > start && strings.TrimSpace(lines[end-1]) == "" {
		end--
	}
	return start, end, title, nil
}

// fencedLines marks the lines inside fenced code blocks, fences included, so a # or a number in
// code is no heading and no list item.
func fencedLines(lines []string) map[int]bool {
	code := map[int]bool{}
	fence := ""
	for i, l := range lines {
		t := strings.TrimLeft(l, " \t")
		switch {
		case fence != "":
			code[i] = true
			if strings.HasPrefix(t, fence) && strings.Trim(t, fence[:1]+" \t") == "" {
				fence = ""
			}
		case strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~"):
			fence, code[i] = t[:3], true
		}
	}
	return code
}

func headingKey(s string) string {
	return strings.ToLower(strings.TrimSpace(strings.Trim(strings.TrimSpace(s), "#")))
}

// matchHeading finds the one heading that the text names: the heading with this title, or else
// the one heading whose title contains it. next is the line of the heading that ends the section,
// or 0 when the section runs to the end.
func matchHeading(headings []sectionHeading, text string) (h sectionHeading, next int, err *contract.Error) {
	want := headingKey(text)
	var found []int
	for _, exact := range []bool{true, false} {
		for i, h := range headings {
			if key := headingKey(h.title); key == want || (!exact && want != "" && strings.Contains(key, want)) {
				found = append(found, i)
			}
		}
		if len(found) > 0 {
			break
		}
	}
	switch {
	case len(found) == 0:
		var titles []string
		for _, h := range headings[:min(len(headings), maxNamedHeadings)] {
			titles = append(titles, strconv.Quote(cutRunes(h.title, 60)))
		}
		return h, 0, contract.Errorf(contract.ResourceNotFound, "no heading matches %q; the file has %d headings, such as %s", text, len(headings), strings.Join(titles, ", "))
	case len(found) > 1:
		var places []string
		for _, i := range found[:min(len(found), maxNamedHeadings)] {
			places = append(places, fmt.Sprintf("line %d %q", headings[i].line, cutRunes(headings[i].title, 60)))
		}
		return h, 0, contract.Errorf(contract.InvalidArgument, "%d headings match %q: %s; pass the whole title of one, or start_line and end_line", len(found), text, strings.Join(places, ", "))
	}
	h = headings[found[0]]
	for _, n := range headings[found[0]+1:] {
		if n.level <= h.level {
			return h, n.line, nil
		}
	}
	return h, 0, nil
}

// itemEnd returns the last line of the list item that starts at the line start, not after limit.
// The item ends before the next heading, the next item of its list, or a line that starts at the
// margin after a blank line, which is the text after the list.
func itemEnd(lines []string, code, isHeading map[int]bool, start, limit int) int {
	blank := false
	for i := start; i < limit; i++ {
		l := lines[i]
		switch {
		case code[i]:
		case isHeading[i], listItem.MatchString(l):
			return i
		case strings.TrimSpace(l) == "":
			blank = true
			continue
		case blank && l[0] != ' ' && l[0] != '\t':
			return i
		}
		blank = false
	}
	return limit
}

func joinInts(list []int) string {
	parts := make([]string, len(list))
	for i, n := range list {
		parts[i] = strconv.Itoa(n)
	}
	return strings.Join(parts, ", ")
}
