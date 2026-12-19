// Package pathglob matches slash-separated paths from a root with globs in gitignore style.
package pathglob

import (
	"errors"
	"path"
	"strings"
)

// Glob matches paths from the root with "/" separators. A segment is a path.Match pattern, "**"
// stands for any number of folders (none too), and {a,b} stands for either. A pattern without a
// "/" matches the file name at any depth, as in gitignore, so "*.go" finds every Go file.
type Glob struct {
	alts []globAlt
}

type globAlt struct {
	segs     []string
	baseName bool
}

const maxGlobAlternatives = 64

var errGlobTooBig = errors.New("the glob has too many {a,b} alternatives")

// Compile compiles a glob; an empty pattern gives a nil Glob, which matches everything.
func Compile(pattern string) (*Glob, error) {
	if pattern == "" {
		return nil, nil
	}
	expanded, err := expandBraces(pattern)
	if err != nil {
		return nil, err
	}
	g := &Glob{}
	for _, p := range expanded {
		// A leading / or ./ anchors the glob at the root, so it never matches at any depth.
		anchored := strings.HasPrefix(p, "/") || strings.HasPrefix(p, "./")
		p = strings.TrimPrefix(strings.TrimPrefix(p, "./"), "/")
		segs := strings.Split(strings.TrimSuffix(p, "/"), "/")
		for _, s := range segs {
			if _, err := path.Match(s, ""); err != nil {
				return nil, err
			}
		}
		g.alts = append(g.alts, globAlt{segs: segs, baseName: len(segs) == 1 && segs[0] != "**" && !anchored})
	}
	return g, nil
}

// Match reports whether rel, a path from the root with "/" separators, matches. A nil glob
// matches everything.
func (g *Glob) Match(rel string) bool {
	if g == nil {
		return true
	}
	parts := strings.Split(rel, "/")
	for _, a := range g.alts {
		if a.baseName {
			if ok, _ := path.Match(a.segs[0], parts[len(parts)-1]); ok {
				return true
			}
		} else if matchSegments(a.segs, parts) {
			return true
		}
	}
	return false
}

func matchSegments(pat, parts []string) bool {
	for len(pat) > 0 {
		if pat[0] == "**" {
			for len(pat) > 0 && pat[0] == "**" {
				pat = pat[1:]
			}
			if len(pat) == 0 {
				return true
			}
			for i := 0; i <= len(parts); i++ {
				if matchSegments(pat, parts[i:]) {
					return true
				}
			}
			return false
		}
		if len(parts) == 0 {
			return false
		}
		if ok, _ := path.Match(pat[0], parts[0]); !ok {
			return false
		}
		pat, parts = pat[1:], parts[1:]
	}
	return len(parts) == 0
}

// expandBraces turns "a.{go,rs}" into "a.go" and "a.rs". An unmatched brace stays as it is.
func expandBraces(p string) ([]string, error) {
	open := strings.IndexByte(p, '{')
	if open < 0 {
		return []string{p}, nil
	}
	depth, last := 0, open+1
	var options []string
	for i := open; i < len(p); i++ {
		switch p[i] {
		case '{':
			depth++
		case ',':
			if depth == 1 {
				options = append(options, p[last:i])
				last = i + 1
			}
		case '}':
			if depth--; depth == 0 {
				options = append(options, p[last:i])
				var out []string
				for _, o := range options {
					rest, err := expandBraces(p[:open] + o + p[i+1:])
					if err != nil {
						return nil, err
					}
					if out = append(out, rest...); len(out) > maxGlobAlternatives {
						return nil, errGlobTooBig
					}
				}
				return out, nil
			}
		}
	}
	return []string{p}, nil
}
