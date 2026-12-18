package doctor

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// plainField is a top-level "key: value" line whose value is a plain (unquoted) YAML scalar.
var plainField = regexp.MustCompile(`^([A-Za-z0-9_-]+):\s+([^\s"'\[{|>].*)$`)

type problem struct {
	warn bool
	text string
}

// frontmatter reads the frontmatter of a text with LF line ends: the YAML between a first line
// "---" and the next line "---". It returns its fields (nil when it is missing, not closed or not
// a YAML map), the problems that some tools read wrong or drop, and whether the text has
// frontmatter. A plain value that holds ": " gets its own warning with the fix, because it is the
// usual mistake: YAML rejects it, and some tools then drop the whole file.
func frontmatter(text string) (map[string]any, []problem, bool) {
	lines := strings.Split(text, "\n")
	end := slices.Index(lines[1:], "---")
	if lines[0] != "---" {
		return nil, nil, false
	}
	if end < 0 {
		return nil, []problem{{false, "the frontmatter has no closing ---"}}, true
	}
	body := strings.Join(lines[1:end+1], "\n")
	var found []problem
	key := ""
	for i, line := range strings.Split(body, "\n") {
		if m := plainField.FindStringSubmatch(line); m != nil {
			key, line = m[1], m[2]
		} else if !strings.HasPrefix(line, " ") || strings.HasPrefix(strings.TrimSpace(line), "#") {
			key = ""
		}
		if v := strings.TrimSpace(line); key != "" && (strings.Contains(v, ": ") || strings.HasSuffix(v, ":")) {
			found = append(found, problem{true, fmt.Sprintf("line %d: the value of %s has \": \" without quotes, "+
				"which breaks YAML; put the value in quotes", i+2, key)})
			key = ""
		}
	}
	fields := map[string]any{}
	if err := yaml.Unmarshal([]byte(body), &fields); err != nil {
		if len(found) == 0 {
			found = append(found, problem{false, "the frontmatter is not valid YAML: " + strings.TrimPrefix(err.Error(), "yaml: ")})
		}
		return nil, found, true
	}
	return fields, found, true
}

// splitList splits a comma list, but not on a comma inside braces, as in "*.{ts,tsx}".
func splitList(value string) []string {
	var items []string
	depth, start := 0, 0
	for i, c := range value + "," {
		switch {
		case c == '{':
			depth++
		case c == '}':
			depth--
		case c == ',' && depth == 0:
			if item := strings.Trim(strings.TrimSpace(value[start:min(i, len(value))]), `'"`); item != "" {
				items = append(items, item)
			}
			start = i + 1
		}
	}
	return items
}

// rulePaths returns the paths: of a rule, a YAML list or a comma list.
func rulePaths(fields map[string]any) []string {
	switch paths := fields["paths"].(type) {
	case string:
		return splitList(paths)
	case []any:
		var out []string
		for _, p := range paths {
			out = append(out, fmt.Sprint(p))
		}
		return out
	}
	return nil
}
