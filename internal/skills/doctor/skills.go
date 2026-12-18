package doctor

import (
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

var (
	skillName   = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	skillFields = []string{"name", "description", "license", "compatibility", "metadata", "allowed-tools"}
)

// checkSkill checks a skill folder against the Agent Skills specification (agentskills.io). It
// returns the ways the skill breaks it and, for a skill without those, the features that only
// some tools read or that run commands without a prompt.
func checkSkill(folder string) (errors, warnings []string) {
	data, err := os.ReadFile(filepath.Join(folder, "SKILL.md"))
	if err != nil {
		return []string{"no SKILL.md"}, nil
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	fields, problems, has := frontmatter(text)
	switch {
	case !has:
		return []string{"no YAML frontmatter"}, nil
	case fields == nil:
		for _, p := range problems {
			errors = append(errors, p.text)
		}
		return errors, nil
	}
	name, _ := fields["name"].(string)
	if !skillName.MatchString(name) || len(name) > 64 {
		errors = append(errors, fmt.Sprintf("name %q: 1-64 of a-z, 0-9 and single inner hyphens", fmt.Sprint(fields["name"])))
	}
	if name != filepath.Base(folder) {
		errors = append(errors, fmt.Sprintf("name %q differs from the folder name", fmt.Sprint(fields["name"])))
	}
	if d, ok := fields["description"].(string); !ok || d == "" || utf8.RuneCountInString(d) > 1024 {
		errors = append(errors, "description: 1-1024 characters")
	}
	if c, _ := fields["compatibility"].(string); utf8.RuneCountInString(c) > 500 {
		errors = append(errors, "compatibility: at most 500 characters")
	}
	if m, ok := fields["metadata"]; ok && !stringMap(m) {
		errors = append(errors, "metadata: a map from string keys to string values")
	}
	for _, target := range links(text) {
		if !exists(filepath.Join(folder, filepath.FromSlash(target))) {
			errors = append(errors, "missing file "+target)
		}
	}
	if len(errors) > 0 {
		return errors, nil
	}
	for _, k := range slices.Sorted(maps.Keys(fields)) {
		if !slices.Contains(skillFields, k) {
			warnings = append(warnings, fmt.Sprintf("field %s is not in the Agent Skills spec; only some tools read it", k))
		}
	}
	if _, ok := fields["allowed-tools"]; ok {
		warnings = append(warnings, "sets allowed-tools, which some tools grant without asking")
	}
	if strings.Contains(text, "!`") {
		warnings = append(warnings, "runs a shell command when it loads (!`...`)")
	}
	return nil, warnings
}

func stringMap(v any) bool {
	m, ok := v.(map[string]any)
	for _, value := range m {
		if _, isString := value.(string); !isString {
			return false
		}
	}
	return ok
}

// CheckKitSkills checks the skills of the kit itself with the doctor's rules, so the kit and the
// projects follow the same ones. It prints one line per problem and returns 1 when there is one.
// scripts/check calls it.
func CheckKitSkills(kitRoot string, stdout, stderr io.Writer) int {
	entries, err := os.ReadDir(filepath.Join(kitRoot, "skills"))
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	code := 0
	for _, e := range entries {
		folder := filepath.Join(kitRoot, "skills", e.Name())
		if !isDir(folder) {
			continue
		}
		errors, warnings := checkSkill(folder)
		for _, p := range append(errors, warnings...) {
			fmt.Fprintf(stdout, "skills/%s: %s\n", e.Name(), p)
			code = 1
		}
	}
	return code
}
