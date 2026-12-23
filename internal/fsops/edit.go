package fsops

import (
	"fmt"
	"strings"

	"github.com/is-equal/nudge/internal/contract"
)

// applyEdits replaces text in order, each edit on the result of the one before. An old_text that
// is not unique fails, so an edit never changes a place that the agent did not mean. limit is the
// most bytes that the text may have after any edit. The size is computed before the result is
// built, because replace_all of a short text by a long one would otherwise allocate gigabytes
// before the limit is checked.
func applyEdits(text string, edits []edit, limit int64) (string, *contract.Error) {
	crlf := strings.Contains(text, "\r\n")
	for i, e := range edits {
		oldText, newText := e.OldText, e.NewText
		if crlf && !strings.Contains(oldText, "\r\n") {
			oldText = strings.ReplaceAll(oldText, "\n", "\r\n")
			newText = strings.ReplaceAll(newText, "\n", "\r\n")
		}
		n := strings.Count(text, oldText)
		switch {
		case oldText == "":
			return "", contract.Errorf(contract.InvalidArgument, "edit %d: old_text is empty", i)
		case n == 0:
			return "", contract.Errorf(contract.ContentMismatch, "edit %d: old_text was not found%s", i, closest(text, oldText, i > 0))
		case n > 1 && !e.ReplaceAll:
			return "", contract.Errorf(contract.AmbiguousTarget, "edit %d: old_text occurs %d times; add context to make it unique or set replace_all", i, n)
		}
		if size := int64(len(text)) + int64(n)*int64(len(newText)-len(oldText)); size > limit {
			return "", limited(fmt.Sprintf("edit %d would make the file %d bytes", i, size), fmt.Sprintf("%d bytes per file", limit), "--max-file-bytes", "replace less text or split the change")
		}
		text = strings.ReplaceAll(text, oldText, newText)
	}
	return text, nil
}

// appendText adds content at the end of text, on a line of its own: a text that does not end with a
// line end gets one first. In a file with CRLF line ends the added lines have them too.
func appendText(text, content string) string {
	end := "\n"
	if strings.Contains(text, "\r\n") {
		end = "\r\n"
		content = strings.ReplaceAll(strings.ReplaceAll(content, "\r\n", "\n"), "\n", "\r\n")
	}
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += end
	}
	return text + content
}

// closest says where the text most like old_text is, so the agent reads those lines again
// instead of the whole file. It gives line numbers and never the lines, because an error holds
// no file content. Each line of old_text votes for the place where the same line, with its
// spaces collapsed, would start the match; the place with the most votes wins.
func closest(text, oldText string, afterEdits bool) string {
	lines := strings.Split(text, "\n")
	want := strings.Split(oldText, "\n")
	at := map[string][]int{}
	for n, l := range lines {
		if k := squash(l); k != "" {
			at[k] = append(at[k], n)
		}
	}
	votes := map[int]int{}
	for j, l := range want {
		k := squash(l)
		if k == "" || len(at[k]) > maxVotesPerLine {
			continue
		}
		for _, n := range at[k] {
			votes[n-j]++
		}
	}
	best, most := 0, 0
	for start, v := range votes {
		if v > most || v == most && start < best {
			best, most = start, v
		}
	}
	const reread = "; read the file again and copy the text exactly"
	if most == 0 {
		return ", and no line of it is in the file" + reread
	}
	first, last := max(best, 0), min(best+len(want), len(lines))-1
	where := fmt.Sprintf("lines %d-%d", first+1, last+1)
	if first == last {
		where = fmt.Sprintf("line %d", first+1)
	}
	if afterEdits {
		where += " of the text after the earlier edits"
	}
	if best >= 0 && best+len(want) <= len(lines) && squash(strings.Join(lines[best:best+len(want)], "\n")) == squash(oldText) {
		return fmt.Sprintf("; %s hold it with other spaces, tabs or indentation: read them again and copy them exactly", where)
	}
	return fmt.Sprintf("; the closest text is at %s, where %d of its %d lines match: read them again and copy them exactly", where, most, len(want))
}

// maxVotesPerLine skips a line that is everywhere in the file, such as a closing brace, so it
// does not decide the place.
const maxVotesPerLine = 50

// squash collapses each run of spaces, tabs and line ends into one space.
func squash(s string) string { return strings.Join(strings.Fields(s), " ") }
