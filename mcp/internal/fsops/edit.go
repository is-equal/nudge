package fsops

import (
	"fmt"
	"strings"

	"github.com/is-equal/nudge/mcp/internal/contract"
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
			return "", contract.Errorf(contract.ContentMismatch, "edit %d: old_text was not found; read the file again and copy the text exactly", i)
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
