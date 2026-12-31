package doctor

import (
	"io/fs"
	"path/filepath"
	"strings"
)

// instructionNames are the instruction files that an agent tool also reads from a subfolder.
var instructionNames = map[string]bool{"AGENTS.md": true, "CLAUDE.md": true, "GEMINI.md": true}

// checkOldCopies warns about a copy of the instruction file in a folder that git ignores, such as
// a clone of the repository inside a build folder. An agent tool reads the instruction file of a
// subfolder when it works there, and an old copy contradicts the file at the root. A copy has the
// title of the instruction file; a file with another title belongs to another project, such as a
// dependency. A folder with a .git file is a worktree or a submodule, whose instruction file
// belongs to its own checkout.
func (c *checker) checkOldCopies() {
	title := firstHeading(c.doc.text)
	if title == "" {
		return
	}
	var found []string
	filepath.WalkDir(c.root, func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil || p == c.root:
		case d.IsDir():
			if d.Name() == ".git" || d.Name() == "node_modules" || isFile(filepath.Join(p, ".git")) {
				return filepath.SkipDir
			}
		case d.Type().IsRegular() && instructionNames[d.Name()] && filepath.Dir(p) != c.root:
			found = append(found, c.rel(p))
		}
		return nil
	})
	if len(found) == 0 {
		return
	}
	// git gives the ignored paths back, and fails when it ignores none.
	out, _ := git(c.root, strings.Join(found, "\x00")+"\x00", "check-ignore", "--stdin", "-z")
	for _, rel := range strings.Split(out, "\x00") {
		if rel == "" {
			continue
		}
		if text := c.read(c.path(rel)); firstHeading(text) == title && text != c.doc.text {
			c.warn("%s: a copy of %s that differs from it, in a folder that git ignores; an agent tool reads it "+
				"when it works in that folder; delete the copy or its folder", rel, c.layout.instructions)
		}
	}
}

// firstHeading returns the first level-one heading of a Markdown text, or "".
func firstHeading(text string) string {
	for _, line := range strings.Split(text, "\n") {
		if title, ok := strings.CutPrefix(line, "# "); ok {
			return strings.TrimSpace(title)
		}
	}
	return ""
}
