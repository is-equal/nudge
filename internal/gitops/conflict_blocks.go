package gitops

import "strings"

type conflictBlock struct {
	OursLabel   string `json:"ours_label"`
	TheirsLabel string `json:"theirs_label"`
	Ours        string `json:"ours"`
	Base        string `json:"base,omitempty"`
	Theirs      string `json:"theirs"`
}

// parseConflictBlocks reads the markers that git writes, with or without the diff3 base.
func parseConflictBlocks(text string) []conflictBlock {
	var blocks []conflictBlock
	var cur *conflictBlock
	var side *strings.Builder
	var ours, base, theirs strings.Builder
	for _, line := range strings.SplitAfter(text, "\n") {
		trimmed := strings.TrimRight(line, "\r\n")
		switch {
		case cur == nil && strings.HasPrefix(trimmed, "<<<<<<<"):
			cur = &conflictBlock{OursLabel: strings.TrimSpace(strings.TrimPrefix(trimmed, "<<<<<<<"))}
			ours.Reset()
			base.Reset()
			theirs.Reset()
			side = &ours
		case cur != nil && strings.HasPrefix(trimmed, "|||||||"):
			side = &base
		case cur != nil && trimmed == "=======":
			side = &theirs
		case cur != nil && strings.HasPrefix(trimmed, ">>>>>>>"):
			cur.TheirsLabel = strings.TrimSpace(strings.TrimPrefix(trimmed, ">>>>>>>"))
			cur.Ours, cur.Base, cur.Theirs = ours.String(), base.String(), theirs.String()
			blocks = append(blocks, *cur)
			cur, side = nil, nil
		case cur != nil:
			side.WriteString(line)
		}
	}
	return blocks
}

// hasConflictMarkers reports a line that starts a conflict marker.
func hasConflictMarkers(text string) bool {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.HasPrefix(line, "<<<<<<< ") || line == "<<<<<<<" || line == "=======" || strings.HasPrefix(line, ">>>>>>> ") || line == ">>>>>>>" {
			return true
		}
	}
	return false
}
