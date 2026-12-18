package gitops

import (
	"bytes"
	"strings"
)

type fileEntry struct {
	Path        string `json:"path"`
	Status      string `json:"status"`
	RenamedFrom string `json:"renamed_from,omitempty"`
}

type statusInfo struct {
	Branch     string
	Upstream   string
	Ahead      int
	Behind     int
	Detached   bool
	Staged     []fileEntry
	Unstaged   []fileEntry
	Untracked  []fileEntry
	Conflicted []fileEntry
	// Counts are exact even when the lists are capped.
	Counts map[string]int
}

var statusWords = map[byte]string{
	'M': "modified", 'A': "added", 'D': "deleted", 'R': "renamed", 'C': "copied", 'T': "type_changed",
}

var conflictKinds = map[string]string{
	"UU": "both_modified", "AA": "both_added", "DD": "both_deleted",
	"AU": "added_by_us", "UA": "added_by_them", "DU": "deleted_by_us", "UD": "deleted_by_them",
}

// statusParser reads `git status --porcelain=v2 --branch -z` as a stream. It keeps at most max
// entries per list and counts all of them.
type statusParser struct {
	st      statusInfo
	max     int
	partial []byte
	pending *fileChangePending
}

type fileChangePending struct {
	xy, path string
}

func newStatusParser(max int) *statusParser {
	return &statusParser{max: max, st: statusInfo{Counts: map[string]int{"staged": 0, "unstaged": 0, "untracked": 0, "conflicted": 0}}}
}

func (p *statusParser) Write(b []byte) (int, error) {
	data := append(p.partial, b...)
	for {
		i := bytes.IndexByte(data, 0)
		if i < 0 {
			break
		}
		p.record(string(data[:i]))
		data = data[i+1:]
	}
	p.partial = append([]byte(nil), data...)
	return len(b), nil
}

func (p *statusParser) result() statusInfo {
	if len(p.partial) > 0 {
		p.record(string(p.partial))
		p.partial = nil
	}
	return p.st
}

func (p *statusParser) record(rec string) {
	if p.pending != nil {
		p.add(p.pending.xy, p.pending.path, rec)
		p.pending = nil
		return
	}
	st := &p.st
	switch {
	case strings.HasPrefix(rec, "# "):
		parseStatusHeader(st, rec[2:])
	case strings.HasPrefix(rec, "1 "):
		if f := strings.SplitN(rec, " ", 9); len(f) == 9 {
			p.add(f[1], f[8], "")
		}
	case strings.HasPrefix(rec, "2 "):
		if f := strings.SplitN(rec, " ", 10); len(f) == 10 {
			p.pending = &fileChangePending{xy: f[1], path: f[9]}
		}
	case strings.HasPrefix(rec, "u "):
		if f := strings.SplitN(rec, " ", 11); len(f) == 11 {
			p.push("conflicted", &st.Conflicted, fileEntry{Path: f[10], Status: conflictKinds[f[1]]})
		}
	case strings.HasPrefix(rec, "? "):
		p.push("untracked", &st.Untracked, fileEntry{Path: rec[2:], Status: "untracked"})
	}
}

func (p *statusParser) push(group string, list *[]fileEntry, e fileEntry) {
	p.st.Counts[group]++
	if len(*list) < p.max {
		*list = append(*list, e)
	}
}

func (p *statusParser) add(xy, path, from string) {
	if len(xy) != 2 {
		return
	}
	if word, ok := statusWords[xy[0]]; ok {
		p.push("staged", &p.st.Staged, fileEntry{Path: path, Status: word, RenamedFrom: from})
	}
	if word, ok := statusWords[xy[1]]; ok {
		p.push("unstaged", &p.st.Unstaged, fileEntry{Path: path, Status: word, RenamedFrom: from})
	}
}

// parseStatus reads a whole output without a cap on the lists.
func parseStatus(raw string) statusInfo {
	p := newStatusParser(int(^uint(0) >> 1))
	p.Write([]byte(raw))
	return p.result()
}

func parseStatusHeader(st *statusInfo, line string) {
	key, value, _ := strings.Cut(line, " ")
	switch key {
	case "branch.head":
		if value == "(detached)" {
			st.Detached = true
			return
		}
		st.Branch = value
	case "branch.upstream":
		st.Upstream = value
	case "branch.ab":
		if fields := strings.Fields(value); len(fields) == 2 {
			st.Ahead = atoi(strings.TrimPrefix(fields[0], "+"))
			st.Behind = atoi(strings.TrimPrefix(fields[1], "-"))
		}
	}
}

func atoi(s string) int {
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0
		}
		n = n*10 + int(c-'0')
	}
	return n
}
