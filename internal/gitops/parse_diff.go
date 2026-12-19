package gitops

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

type fileChange struct {
	Path      string `json:"path"`
	Status    string `json:"status"`
	OldPath   string `json:"old_path,omitempty"`
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
	Binary    bool   `json:"binary"`
	// Protected marks a secret file of nudge.yaml: it is listed, and left out of every patch.
	Protected bool `json:"protected,omitempty"`
}

var changeWords = map[byte]string{
	'M': "modified", 'A': "added", 'D': "deleted", 'R': "renamed", 'C': "copied", 'T': "type_changed", 'U': "unmerged",
}

// parseNameStatus reads `--name-status -z`.
func parseNameStatus(raw string) []fileChange {
	tokens := splitNul(raw)
	var changes []fileChange
	for i := 0; i < len(tokens); i++ {
		code := tokens[i]
		word := changeWords[code[0]]
		if word == "" {
			word = "modified"
		}
		if code[0] == 'R' || code[0] == 'C' {
			if i+2 >= len(tokens) {
				break
			}
			changes = append(changes, fileChange{Path: tokens[i+2], OldPath: tokens[i+1], Status: word})
			i += 2
			continue
		}
		if i+1 >= len(tokens) {
			break
		}
		changes = append(changes, fileChange{Path: tokens[i+1], Status: word})
		i++
	}
	return changes
}

type lineCount struct {
	adds, dels int
	binary     bool
}

// parseNumstat reads `--numstat -z` into counts keyed by the new path.
func parseNumstat(raw string) map[string]lineCount {
	counts := map[string]lineCount{}
	records := strings.Split(raw, "\x00")
	for i := 0; i < len(records); i++ {
		parts := strings.SplitN(records[i], "\t", 3)
		if len(parts) != 3 {
			continue
		}
		path := parts[2]
		if path == "" && i+2 < len(records) {
			path = records[i+2]
			i += 2
		}
		c := lineCount{binary: parts[0] == "-"}
		c.adds, c.dels = atoi(parts[0]), atoi(parts[1])
		counts[path] = c
	}
	return counts
}

func mergeCounts(changes []fileChange, counts map[string]lineCount) []fileChange {
	for i := range changes {
		c := counts[changes[i].Path]
		changes[i].Additions, changes[i].Deletions, changes[i].Binary = c.adds, c.dels, c.binary
	}
	return changes
}

func isoTime(unix, zone string) string {
	sec, err := strconv.ParseInt(unix, 10, 64)
	if err != nil {
		return ""
	}
	loc := time.UTC
	if len(zone) == 5 {
		offset := atoi(zone[1:3])*3600 + atoi(zone[3:5])*60
		if zone[0] == '-' {
			offset = -offset
		}
		loc = time.FixedZone(zone, offset)
	}
	return time.Unix(sec, 0).In(loc).Format(time.RFC3339)
}

type blameHunk struct {
	Start   int      `json:"start"`
	End     int      `json:"end"`
	SHA     string   `json:"sha"`
	Author  string   `json:"author"`
	Date    string   `json:"date"`
	Summary string   `json:"summary"`
	Lines   []string `json:"lines,omitempty"`
}

// parseBlame reads `git blame --porcelain` into hunks of consecutive lines with one commit.
func parseBlame(raw string, withText bool) []blameHunk {
	type meta struct{ author, time, tz, summary string }
	metas := map[string]*meta{}
	var hunks []blameHunk
	var cur *meta
	var sha string
	var line int
	for _, l := range strings.Split(raw, "\n") {
		if strings.HasPrefix(l, "\t") {
			appendBlameLine(&hunks, sha, line, strings.TrimPrefix(l, "\t"), withText)
			continue
		}
		fields := strings.Fields(l)
		if len(fields) >= 3 && len(fields[0]) >= 40 && isHex(fields[0]) {
			sha, line = fields[0], atoi(fields[2])
			if metas[sha] == nil {
				metas[sha] = &meta{}
			}
			cur = metas[sha]
			continue
		}
		if cur == nil {
			continue
		}
		key, value, _ := strings.Cut(l, " ")
		switch key {
		case "author":
			cur.author = value
		case "author-time":
			cur.time = value
		case "author-tz":
			cur.tz = value
		case "summary":
			cur.summary = value
		}
	}
	for i := range hunks {
		m := metas[hunks[i].SHA]
		hunks[i].Author, hunks[i].Date, hunks[i].Summary = m.author, isoTime(m.time, m.tz), m.summary
	}
	return hunks
}

func appendBlameLine(hunks *[]blameHunk, sha string, line int, text string, withText bool) {
	h := *hunks
	if n := len(h); n > 0 && h[n-1].SHA == sha && h[n-1].End == line-1 {
		h[n-1].End = line
		if withText {
			h[n-1].Lines = append(h[n-1].Lines, text)
		}
		return
	}
	next := blameHunk{Start: line, End: line, SHA: sha}
	if withText {
		next.Lines = []string{text}
	}
	*hunks = append(h, next)
}

func isHex(s string) bool {
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return s != ""
}

type reflogEntry struct {
	Selector string `json:"selector"`
	SHA      string `json:"sha"`
	Action   string `json:"action"`
	Message  string `json:"message"`
	Date     string `json:"date"`
}

// parseReflog reads entries formatted as `%H NUL %gd NUL %gs` with an ISO date selector.
func parseReflog(raw string, ref string) []reflogEntry {
	var entries []reflogEntry
	for i, l := range nonEmptyLines(raw) {
		f := strings.SplitN(l, "\x00", 3)
		if len(f) != 3 {
			continue
		}
		date := ""
		if a, b := strings.Index(f[1], "@{"), strings.LastIndex(f[1], "}"); a >= 0 && b > a {
			date = f[1][a+2 : b]
		}
		action, _, _ := strings.Cut(f[2], ":")
		entries = append(entries, reflogEntry{Selector: fmt.Sprintf("%s@{%d}", ref, i), SHA: f[0], Action: action, Message: f[2], Date: date})
	}
	return entries
}
