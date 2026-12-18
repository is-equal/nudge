package doctor

import (
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/is-equal/nudge/internal/skills/markdown"
)

var (
	beginLine = regexp.MustCompile(`^<!-- nudge:begin (\S+) v(\d+) -->[ \t]*\r?$`)
	endLine   = regexp.MustCompile(`^<!-- nudge:end (\S+) -->[ \t]*\r?$`)
)

// block is one nudge block: its id and version, its byte span and its lines (1-based) in the
// text, and its text with LF line ends.
type block struct {
	id                  string
	version             int
	start, end          int
	firstLine, lastLine int
	text                string
}

// doc is an instruction file or a kit template: its text, its Markdown structure and its nudge
// blocks.
type doc struct {
	text     string
	lines    []string
	page     *markdown.Page
	blocks   []block
	unclosed string // the id of a begin marker without an end marker
}

// parseDoc reads the structure of a text, which may have CRLF line ends. A marker counts only on
// its own line and outside code, because a doc may show a block as an example.
func parseDoc(text string) *doc {
	d := &doc{text: text, lines: strings.Split(text, "\n"), page: markdown.Parse([]byte(text))}
	var open *block
	offset := 0
	for i, line := range d.lines {
		start := offset
		offset += len(line) + 1
		switch {
		case d.page.Code[i+1]:
		case open == nil:
			if m := beginLine.FindStringSubmatch(line); m != nil {
				version, _ := strconv.Atoi(m[2])
				open = &block{id: m[1], version: version, start: start, firstLine: i + 1}
			}
		default:
			if m := endLine.FindStringSubmatch(line); m != nil && m[1] == open.id {
				open.end, open.lastLine = min(offset, len(text)), i+1
				body := strings.ReplaceAll(text[open.start:open.end], "\r\n", "\n")
				open.text = strings.TrimRight(body, "\n") + "\n"
				d.blocks = append(d.blocks, *open)
				open = nil
			}
		}
	}
	if open != nil {
		d.unclosed = open.id
	}
	return d
}

func (d *doc) hasMarker() bool { return len(d.blocks) > 0 || d.unclosed != "" }

// inBlock reports whether a line lies in a nudge block.
func (d *doc) inBlock(line int) bool {
	for _, b := range d.blocks {
		if line >= b.firstLine && line <= b.lastLine {
			return true
		}
	}
	return false
}

// projectSections returns the "## " titles outside the kit blocks: the sections that each
// project fills in.
func (d *doc) projectSections() []string {
	var titles []string
	for _, h := range d.page.Headings {
		if h.Level == 2 && !d.inBlock(h.Line) {
			titles = append(titles, h.Text)
		}
	}
	return titles
}

// section returns the body of the "## title" section: its lines up to the next heading of
// level 1 or 2.
func (d *doc) section(title string) (string, bool) {
	for i, h := range d.page.Headings {
		if h.Level != 2 || h.Text != title {
			continue
		}
		end := len(d.lines)
		for _, next := range d.page.Headings[i+1:] {
			if next.Level <= 2 {
				end = next.Line - 1
				break
			}
		}
		return strings.Join(d.lines[h.Line:end], "\n"), true
	}
	return "", false
}

// copyState is how a kit copy of the project compares with the kit.
type copyState int

const (
	same copyState = iota
	differs
	missing
	duplicate
)

// kitCopy is one kit copy of a project, a kit block of the instruction file or a generic rule,
// and how it compares with the kit.
type kitCopy struct {
	rule  bool
	name  string // the block id, or the slash path of the rule in the project
	state copyState
	have  string // the project's text with LF line ends ("" when missing)
	want  string // the kit's text with LF line ends
	mine  block  // the project's block
	kit   block  // the kit's block
	count int    // the copies of a duplicate block
	// lineEnd is the line end of the project's rule, "\n" for a missing one.
	lineEnd string
}

// compareKit compares the kit blocks of the instruction file and the generic rules of the project
// with the kit. read reads a file; a missing rule is never read. The kit blocks come in the order
// of the template, then the rules in the order of their names.
func compareKit(mine, template *doc, root, rules, kit string, read func(string) (string, error)) ([]kitCopy, error) {
	count, first := map[string]int{}, map[string]block{}
	for _, b := range mine.blocks {
		if count[b.id]++; count[b.id] == 1 {
			first[b.id] = b
		}
	}
	var copies []kitCopy
	seen := map[string]bool{}
	for _, k := range template.blocks {
		if seen[k.id] {
			continue
		}
		seen[k.id] = true
		c := kitCopy{name: k.id, want: k.text, kit: k, mine: first[k.id], have: first[k.id].text, count: count[k.id]}
		switch {
		case c.count > 1:
			c.state = duplicate
		case c.count == 0:
			c.state = missing
		case c.have != c.want:
			c.state = differs
		}
		copies = append(copies, c)
	}
	for _, kitRule := range mdFiles(filepath.Join(kit, "templates", "rules")) {
		want, err := read(kitRule)
		if err != nil {
			return nil, err
		}
		c := kitCopy{rule: true, name: rules + "/" + filepath.Base(kitRule), want: strings.ReplaceAll(want, "\r\n", "\n"),
			state: missing, lineEnd: "\n"}
		if path := filepath.Join(root, filepath.FromSlash(c.name)); isFile(path) {
			have, err := read(path)
			if err != nil {
				return nil, err
			}
			c.have, c.state, c.lineEnd = strings.ReplaceAll(have, "\r\n", "\n"), same, lineEnd(have)
			if c.have != c.want {
				c.state = differs
			}
		}
		copies = append(copies, c)
	}
	return copies, nil
}
