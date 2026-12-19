package doctor

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/is-equal/nudge/internal/secretfiles"
)

const claudeSettings = ".claude/settings.json"

// checkClaudeDeny checks the permissions.deny list of Claude Code's project settings: each rule
// once, in one form, and a Read and an Edit rule for each secret-file pattern of nudge.yaml, as
// the setup skill writes them. With the sandbox on it also checks the forms that the sandbox
// reads alike for the shell, and the allowRead entry of each exception.
func (c *checker) checkClaudeDeny() {
	var deny, allowRead []string
	sandbox := false
	if p := c.path(claudeSettings); isFile(p) {
		var s struct {
			Permissions struct {
				Deny []string `json:"deny"`
			} `json:"permissions"`
			Sandbox struct {
				Enabled    bool `json:"enabled"`
				Filesystem struct {
					AllowRead []string `json:"allowRead"`
				} `json:"filesystem"`
			} `json:"sandbox"`
		}
		if err := json.Unmarshal([]byte(c.read(p)), &s); err != nil {
			c.error("%s: %v", claudeSettings, err)
			return
		}
		deny, sandbox, allowRead = s.Permissions.Deny, s.Sandbox.Enabled, s.Sandbox.Filesystem.AllowRead
	}
	patterns, ok := c.secretPatterns()
	if !ok || (len(deny) == 0 && len(patterns) == 0) {
		return
	}
	problems := false
	seen := map[string]string{}
	var repeated []string
	for _, rule := range deny {
		key := sameRule(rule)
		if first, ok := seen[key]; ok {
			repeated = append(repeated, describeRepeat(first, rule))
			continue
		}
		seen[key] = rule
	}
	if len(repeated) > 0 {
		problems = true
		c.warn("%s: permissions.deny repeats %s; keep each rule once", claudeSettings, strings.Join(repeated, ", "))
	}
	var missing, wider, narrow, reopen []string
	for _, p := range patterns {
		for _, tool := range []string{"Read", "Edit"} {
			rule := tool + "(" + p + ")"
			if written, ok := seen[sameRule(rule)]; ok {
				// The sandbox ignores an exception, so only the form of a deny pattern matters to it.
				if want := tool + "(" + ClaudeRule(p) + ")"; sandbox && !strings.HasPrefix(p, "!") && written != want {
					narrow = append(narrow, fmt.Sprintf("%s as %s", written, want))
				}
				continue
			}
			if w, ok := widerRule(seen, tool, p); ok {
				if strings.HasPrefix(p, "!") {
					wider = append(wider, fmt.Sprintf("%s for %s", w, p))
				}
				continue
			}
			missing = append(missing, tool+"("+ClaudeRule(p)+")")
		}
		if allow, ok := SandboxAllowRead(p); ok && sandbox && !slices.Contains(allowRead, allow) {
			reopen = append(reopen, allow)
		}
	}
	if len(missing) > 0 {
		problems = true
		c.warn("%s: permissions.deny lacks %s for the secret files of %s; run the setup skill", claudeSettings, strings.Join(missing, ", "), secretfiles.ConfigFile)
	}
	if len(wider) > 0 {
		problems = true
		c.warn("%s: permissions.deny opens more files than %s: %s; write the exception as %s has it", claudeSettings, secretfiles.ConfigFile, strings.Join(wider, ", "), secretfiles.ConfigFile)
	}
	if len(narrow) > 0 {
		problems = true
		c.warn("%s: the sandbox blocks less for the shell than %s says; write %s", claudeSettings, secretfiles.ConfigFile, strings.Join(narrow, ", "))
	}
	if len(reopen) > 0 {
		problems = true
		c.warn("%s: the sandbox ignores the exceptions of permissions.deny; add %s to sandbox.filesystem.allowRead", claudeSettings, strings.Join(reopen, ", "))
	}
	if !problems {
		c.ok("%s: permissions.deny has each rule once and covers the secret files", claudeSettings)
	}
}

// ClaudeRule is the path of the Read and Edit rules for a secret_files pattern, in the form that
// Claude Code's file tools and its sandbox read alike (measured on 2026-12-19, macOS and Linux).
// The sandbox matches a pattern without a slash only at the root, so such a pattern gets **/; a
// folder gets /** too; a pattern with a slash inside stays anchored at the project root. An
// exception keeps its !, which the file tools read and the sandbox ignores (SandboxAllowRead).
func ClaudeRule(pattern string) string {
	neg := strings.HasPrefix(pattern, "!")
	p := strings.TrimPrefix(strings.TrimPrefix(pattern, "!"), "/")
	dir := strings.HasSuffix(p, "/")
	body := strings.TrimSuffix(p, "/")
	if !strings.Contains(body, "/") && !strings.HasPrefix(body, "**") {
		body = "**/" + body
	}
	if dir {
		body += "/**"
	}
	if neg {
		body = "!" + body
	}
	return body
}

// SandboxAllowRead is the sandbox.filesystem.allowRead entry that opens an exception again for
// the shell, because the sandbox ignores the ! of a deny rule; ok is false for a pattern that is
// no exception.
func SandboxAllowRead(pattern string) (string, bool) {
	if !strings.HasPrefix(pattern, "!") {
		return "", false
	}
	return "./" + ClaudeRule(strings.TrimPrefix(pattern, "!")), true
}

// secretPatterns returns the secret_files patterns of the project's nudge.yaml; ok is false when
// the file cannot be read, which is reported.
func (c *checker) secretPatterns() ([]string, bool) {
	p := c.path(secretfiles.ConfigFile)
	if !isFile(p) {
		return nil, true
	}
	var cfg struct {
		SecretFiles []string `yaml:"secret_files"`
	}
	if err := yaml.Unmarshal([]byte(c.read(p)), &cfg); err != nil {
		c.error("%s: %v", secretfiles.ConfigFile, err)
		return nil, false
	}
	if err := secretfiles.Parse([]byte(c.read(p))).Err(); err != nil {
		c.error("%s: %v", secretfiles.ConfigFile, err)
		return nil, false
	}
	return cfg.SecretFiles, true
}

// sameRule gives the forms of one rule the same key. Claude Code matches a bare file name at any
// depth, so Read(.env) and Read(**/.env) are the same rule, and so are Read(!.env.example) and
// Read(!**/.env.example). It matches a folder of a deny rule at any depth too, so secrets/,
// secrets/** and **/secrets/** are one folder.
func sameRule(rule string) string {
	open := strings.IndexByte(rule, '(')
	if open < 0 || !strings.HasSuffix(rule, ")") {
		return rule
	}
	tool, path := rule[:open], rule[open+1:len(rule)-1]
	neg := strings.HasPrefix(path, "!")
	path = strings.TrimPrefix(path, "!")
	if dir, ok := strings.CutSuffix(path, "/**"); ok {
		path = dir + "/"
	}
	if rest, ok := strings.CutPrefix(path, "**/"); ok && !strings.Contains(strings.TrimSuffix(rest, "/"), "/") {
		path = rest
	}
	if neg {
		path = "!" + path
	}
	return tool + "(" + path + ")"
}

// widerRule finds a rule of tool that names the same file as pattern but at any depth, such as
// Read(**/key.pem) for config/key.pem: it covers a deny pattern and opens more for an exception.
func widerRule(seen map[string]string, tool, pattern string) (string, bool) {
	neg := strings.HasPrefix(pattern, "!")
	p := strings.TrimPrefix(pattern, "!")
	for i := strings.IndexByte(p, '/'); i >= 0 && i < len(p)-1; i = nextSlash(p, i) {
		tail := p[i+1:]
		key := "**/" + tail
		if neg {
			key = "!" + key
		}
		if rule, ok := seen[sameRule(tool+"("+key+")")]; ok {
			return rule, true
		}
	}
	return "", false
}

func nextSlash(p string, i int) int {
	if j := strings.IndexByte(p[i+1:], '/'); j >= 0 {
		return i + 1 + j
	}
	return -1
}

func describeRepeat(first, again string) string {
	if first == again {
		return first
	}
	return fmt.Sprintf("%s as %s", first, again)
}
