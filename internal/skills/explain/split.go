package explain

import (
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/is-equal/nudge/internal/skills/cli"
)

const splitUsage = `usage: nudge explain check-split ORIGINAL NEW [NEW ...]

Check that a restructured page lost no rule.

ORIGINAL is a copy of the page saved before the change (for example from
` + "`git show HEAD:<path>`" + `). Every table row and every list item of ORIGINAL must appear,
word for word, in one of the NEW pages. A line that you changed on purpose (a link that now
points to the reference page) shows up as missing: check it by hand and say why in the report.
Exit code 1 means at least one item is missing.
`

var (
	fence    = regexp.MustCompile("^\\s*(`{3,}|~{3,})")
	divider  = regexp.MustCompile(`^\|[\s:|-]+\|$`)
	listItem = regexp.MustCompile(`^\s*(?:\d+\.|[-*])\s+(.*)`)
)

// items returns the table rows, and the list items joined with their continuation lines, of a
// Markdown page; code blocks left out.
func items(text string) []string {
	var out []string
	inItem, open := false, ""
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if m := fence.FindStringSubmatch(line); m != nil || open != "" {
			if m != nil && open == "" {
				open = m[1]
			} else if m != nil && m[1] == open {
				open = ""
			}
			inItem = false
			continue
		}
		switch m := listItem.FindStringSubmatch(line); {
		case strings.HasPrefix(line, "|") && !divider.MatchString(trimmed):
			out, inItem = append(out, trimmed), false
		case m != nil:
			out, inItem = append(out, strings.TrimSpace(m[1])), true
		case inItem && strings.HasPrefix(line, "  ") && trimmed != "":
			out[len(out)-1] += " " + trimmed
		default:
			inItem = false
		}
	}
	return out
}

func checkSplit(args []string, stdout, stderr io.Writer) int {
	c := cli.New("nudge explain check-split", splitUsage)
	pages, code, ok := c.Parse(args, stdout, stderr)
	if !ok {
		return code
	}
	if len(pages) < 2 {
		return c.UsageError(stderr, "give the original page and at least one new page")
	}
	var original []string
	found := map[string]bool{}
	for i, p := range pages {
		data, err := readText(p)
		if err != nil {
			fmt.Fprintf(stderr, "nudge explain check-split: %v\n", err)
			return 2
		}
		if i == 0 {
			original = items(string(data))
			continue
		}
		for _, it := range items(string(data)) {
			found[it] = true
		}
	}
	missing := 0
	for _, o := range original {
		if !found[o] {
			missing++
			if r := []rune(o); len(r) > 200 {
				o = string(r[:200])
			}
			fmt.Fprintln(stdout, "missing: "+o)
		}
	}
	fmt.Fprintf(stderr, "%d items, %d missing\n", len(original), missing)
	if missing > 0 {
		return 1
	}
	return 0
}
