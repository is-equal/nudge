// Package secretfiles reads the secret files that a project lists in its nudge.yaml, so that the
// MCP servers never return their content.
//
// nudge.yaml lists them under secret_files, in gitignore syntax: a pattern without "/" matches a
// name at any depth, "**" any number of folders, and a "!" pattern after it takes a path out
// again. The last pattern that matches wins, and a pattern that matches a folder covers what is
// below it. Matching ignores case, because a case-insensitive disk opens .ENV for .env.
//
// The file is versioned, so a checkout of an older commit can take it off the disk while an
// untracked .env stays. The servers therefore add the nudge.yaml of the main branch (MainRefs),
// read through git: a file is secret when any of the lists says so.
package secretfiles

import (
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/is-equal/nudge/internal/pathglob"
)

// ConfigFile is the project file, at the root, that holds the secret-file patterns.
const ConfigFile = "nudge.yaml"

type rule struct {
	glob  *pathglob.Glob
	allow bool
}

// Rules are the secret-file patterns of one project. When nudge.yaml cannot be used, every path
// counts as secret, so a broken list never lets a secret through.
type Rules struct {
	rules []rule
	err   error
	// parts, when set, are lists of which any can make a path secret.
	parts []*Rules
}

// MainRefs are the tips of the main branch whose nudge.yaml also counts. A missing ref is skipped.
var MainRefs = []string{"refs/remotes/origin/HEAD", "refs/heads/main", "refs/heads/master"}

// Combine returns the rules under which a path is secret when any of lists says so.
func Combine(lists ...*Rules) *Rules {
	var parts []*Rules
	for _, l := range lists {
		if l != nil && !l.None() {
			parts = append(parts, l)
		}
	}
	if len(parts) == 1 {
		return parts[0]
	}
	return &Rules{parts: parts}
}

// Load reads nudge.yaml at the top of fsys. A missing file gives rules that match nothing.
func Load(fsys fs.FS) *Rules {
	raw, err := fs.ReadFile(fsys, ConfigFile)
	if errors.Is(err, fs.ErrNotExist) {
		return &Rules{}
	}
	if err != nil {
		return &Rules{err: err}
	}
	return Parse(raw)
}

// Parse reads the content of a nudge.yaml.
func Parse(raw []byte) *Rules {
	var cfg struct {
		SecretFiles []string `yaml:"secret_files"`
	}
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		return &Rules{err: err}
	}
	r := &Rules{}
	for _, p := range cfg.SecretFiles {
		allow := strings.HasPrefix(p, "!")
		p = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(p, "!")))
		g, err := pathglob.Compile(p)
		if err != nil || g == nil {
			return &Rules{err: fmt.Errorf("secret_files has an invalid pattern %q", p)}
		}
		r.rules = append(r.rules, rule{glob: g, allow: allow})
	}
	return r
}

// Err says why nudge.yaml cannot be used, or nil.
func (r *Rules) Err() error {
	for _, p := range r.parts {
		if err := p.Err(); err != nil {
			return err
		}
	}
	return r.err
}

// None reports whether no path can be secret: the list is empty and usable.
func (r *Rules) None() bool { return r.err == nil && len(r.rules) == 0 && len(r.parts) == 0 }

// Match reports whether rel, a path from the project root with "/" separators, is a secret file.
func (r *Rules) Match(rel string) bool {
	for _, p := range r.parts {
		if p.Match(rel) {
			return true
		}
	}
	if r.err != nil {
		return true
	}
	rel = strings.ToLower(strings.TrimPrefix(rel, "./"))
	secret := false
	for _, ru := range r.rules {
		if ru.allow {
			if ru.glob.Match(rel) {
				secret = false
			}
		} else if ru.glob.Match(rel) || coversAncestor(ru.glob, rel) {
			secret = true
		}
	}
	return secret
}

func coversAncestor(g *pathglob.Glob, rel string) bool {
	for i := strings.LastIndexByte(rel, '/'); i > 0; i = strings.LastIndexByte(rel[:i], '/') {
		if g.Match(rel[:i]) {
			return true
		}
	}
	return false
}
