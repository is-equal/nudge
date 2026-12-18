package fsops

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/is-equal/nudge/mcp/internal/contract"
)

type hunk struct {
	oldStart int
	oldLines []string
	newLines []string
	// newNoEOL and oldNoEOL record "\ No newline at end of file" after the last line of a side.
	oldNoEOL, newNoEOL bool
}

type fileLine struct {
	text string
	eol  string
}

// applyPatch applies the hunks of a unified diff to text. A hunk applies at its stated line, or
// at the one other place where its old lines match exactly. The file headers are ignored.
func applyPatch(text string, patch string) (string, []string, *contract.Error) {
	hunks, e := parseHunks(patch)
	if e != nil {
		return "", nil, e
	}
	return applyHunks(text, hunks)
}

func applyHunks(text string, hunks []hunk) (string, []string, *contract.Error) {
	lines := splitFileLines(text)
	eol := "\n"
	if strings.Contains(text, "\r\n") {
		eol = "\r\n"
	}
	var warnings []string
	delta := 0
	for i, h := range hunks {
		at, warning, e := locateHunk(lines, h, delta, i+1)
		if e != nil {
			return "", nil, e
		}
		if warning != "" {
			warnings = append(warnings, warning)
		}
		lines = replaceLines(lines, h, at, eol)
		delta += len(h.newLines) - len(h.oldLines)
	}
	var out strings.Builder
	for _, l := range lines {
		out.WriteString(l.text)
		out.WriteString(l.eol)
	}
	return out.String(), warnings, nil
}

func parseHunks(patch string) ([]hunk, *contract.Error) {
	var hunks []hunk
	var cur *hunk
	var last *[]string
	rawLines := strings.Split(strings.ReplaceAll(patch, "\r\n", "\n"), "\n")
	if rawLines[len(rawLines)-1] == "" {
		rawLines = rawLines[:len(rawLines)-1]
	}
	for _, raw := range rawLines {
		if strings.HasPrefix(raw, "@@") {
			start, e := parseHunkStart(raw)
			if e != nil {
				return nil, e
			}
			hunks = append(hunks, hunk{oldStart: start})
			cur, last = &hunks[len(hunks)-1], nil
			continue
		}
		if cur == nil {
			continue
		}
		if strings.HasPrefix(raw, `\`) {
			markNoEOL(cur, last)
			continue
		}
		var sign byte = ' '
		body := raw
		if raw != "" {
			sign, body = raw[0], raw[1:]
		}
		switch sign {
		case ' ':
			cur.oldLines, cur.newLines = append(cur.oldLines, body), append(cur.newLines, body)
			last = nil
		case '-':
			cur.oldLines = append(cur.oldLines, body)
			last = &cur.oldLines
		case '+':
			cur.newLines = append(cur.newLines, body)
			last = &cur.newLines
		default:
			return nil, contract.Errorf(contract.InvalidArgument, "patch line %q does not start with a space, + or -", raw)
		}
	}
	if len(hunks) == 0 {
		return nil, contract.Errorf(contract.InvalidArgument, "the patch has no hunk; each hunk starts with a line like @@ -1,3 +1,4 @@")
	}
	return hunks, nil
}

// markNoEOL handles "\ No newline at end of file" for the side of the previous line. After a
// context line it applies to both sides.
func markNoEOL(h *hunk, last *[]string) {
	switch {
	case last == nil:
		h.oldNoEOL, h.newNoEOL = true, true
	case last == &h.oldLines:
		h.oldNoEOL = true
	default:
		h.newNoEOL = true
	}
}

func parseHunkStart(header string) (int, *contract.Error) {
	fields := strings.Fields(header)
	if len(fields) < 3 || !strings.HasPrefix(fields[1], "-") {
		return 0, contract.Errorf(contract.InvalidArgument, "hunk header %q is not like @@ -1,3 +1,4 @@", header)
	}
	num, _, _ := strings.Cut(fields[1][1:], ",")
	n, err := strconv.Atoi(num)
	if err != nil || n < 0 {
		return 0, contract.Errorf(contract.InvalidArgument, "hunk header %q has no valid start line", header)
	}
	return n, nil
}

func splitFileLines(text string) []fileLine {
	var lines []fileLine
	for text != "" {
		i := strings.IndexByte(text, '\n')
		if i < 0 {
			lines = append(lines, fileLine{text: text})
			break
		}
		body, eol := text[:i], "\n"
		if strings.HasSuffix(body, "\r") {
			body, eol = body[:len(body)-1], "\r\n"
		}
		lines = append(lines, fileLine{body, eol})
		text = text[i+1:]
	}
	return lines
}

func matchesAt(lines []fileLine, old []string, at int) bool {
	if at < 0 || at+len(old) > len(lines) {
		return false
	}
	for i, o := range old {
		if lines[at+i].text != o {
			return false
		}
	}
	return true
}

// locateHunk returns the index of the first line the hunk replaces.
func locateHunk(lines []fileLine, h hunk, delta, number int) (int, string, *contract.Error) {
	stated := h.oldStart - 1 + delta
	if len(h.oldLines) == 0 {
		stated = h.oldStart + delta
		if stated < 0 || stated > len(lines) {
			return 0, "", contract.Errorf(contract.ContentMismatch, "hunk %d: the insert point is after the end of the file", number)
		}
		return stated, "", nil
	}
	if matchesAt(lines, h.oldLines, stated) {
		return stated, "", nil
	}
	var found []int
	for at := 0; at+len(h.oldLines) <= len(lines); at++ {
		if matchesAt(lines, h.oldLines, at) {
			found = append(found, at)
		}
	}
	switch len(found) {
	case 0:
		return 0, "", contract.Errorf(contract.ContentMismatch, "hunk %d: its old lines are not in the file near line %d; read the file again and make a new patch", number, stated+1)
	case 1:
		return found[0], fmt.Sprintf("hunk %d applied at line %d instead of line %d (offset %+d)", number, found[0]+1, stated+1, found[0]-stated), nil
	}
	return 0, "", contract.Errorf(contract.AmbiguousTarget, "hunk %d: its old lines match %d places and not the stated line %d; add context lines", number, len(found), stated+1)
}

func replaceLines(lines []fileLine, h hunk, at int, eol string) []fileLine {
	atEnd := at+len(h.oldLines) >= len(lines)
	replacement := make([]fileLine, len(h.newLines))
	for i, text := range h.newLines {
		replacement[i] = fileLine{text, eol}
		if old := at + i; old < len(lines) && old < at+len(h.oldLines) && lines[old].text == text {
			replacement[i].eol = lines[old].eol
		}
	}
	if atEnd && len(replacement) > 0 {
		if h.newNoEOL {
			replacement[len(replacement)-1].eol = ""
		} else if replacement[len(replacement)-1].eol == "" {
			replacement[len(replacement)-1].eol = eol
		}
	}
	out := append([]fileLine{}, lines[:at]...)
	out = append(out, replacement...)
	return append(out, lines[at+len(h.oldLines):]...)
}
