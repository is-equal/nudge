// Package explain holds the checks of the explain skill: the links and anchors of the docs, the
// SVG diagrams, the split of a restructured page and the docs folder.
package explain

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/is-equal/nudge/internal/skills/cli"
)

const usage = `usage: nudge explain SUBCOMMAND [ARGS]

Subcommands:
  check-links   check the links, bare paths, anchors and section names that point to the docs
  check-svg     check hand-written SVG diagrams against the diagram conventions
  check-split   check that a restructured page lost no table row and no list item
  docs-folder   print the docs folder of the project

Run each subcommand from the root of the project. Each one prints its usage with --help.
Exit codes: 0 nothing found, 1 at least one finding, 2 wrong usage.
`

// Main runs `nudge explain SUBCOMMAND`. It returns the exit code.
func Main(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	run := map[string]func([]string, io.Writer, io.Writer) int{
		"check-links": checkLinks,
		"check-svg":   checkSVG,
		"check-split": checkSplit,
		"docs-folder": docsFolder,
	}[args[0]]
	switch {
	case run != nil:
		return run(args[1:], stdout, stderr)
	case args[0] == "-h" || args[0] == "--help" || args[0] == "help":
		fmt.Fprint(stdout, usage)
		return 0
	}
	fmt.Fprintf(stderr, "nudge explain: unknown subcommand %q\n\n%s", args[0], usage)
	return 2
}

// docsRoot is the given folder, or else the first usual docs folder that exists, or else docs.
// It is relative to the current folder, with forward slashes, as git gives the paths.
func docsRoot(given string) string {
	if given != "" {
		return relPath(given)
	}
	for _, c := range []string{"docs", "doc", "documentation"} {
		if st, err := os.Stat(c); err == nil && st.IsDir() {
			return c
		}
	}
	return "docs"
}

// relPath is a path relative to the current folder, with forward slashes. A folder reached
// through a link, as /tmp on macOS, still gives a path inside the current folder.
func relPath(p string) string {
	abs, err := filepath.Abs(p)
	wd, err2 := os.Getwd()
	if err != nil || err2 != nil {
		return filepath.ToSlash(filepath.Clean(p))
	}
	rel, err := filepath.Rel(wd, abs)
	if err != nil {
		return filepath.ToSlash(abs)
	}
	if outside(filepath.ToSlash(rel)) {
		realWd, err := filepath.EvalSymlinks(wd)
		realAbs, err2 := filepath.EvalSymlinks(abs)
		if err == nil && err2 == nil {
			if r, err := filepath.Rel(realWd, realAbs); err == nil && !outside(filepath.ToSlash(r)) {
				rel = r
			}
		}
	}
	return filepath.ToSlash(rel)
}

// outside says whether a relative path leaves its folder.
func outside(rel string) bool { return rel == ".." || strings.HasPrefix(rel, "../") }

// readText reads a file with its CRLF line ends made LF.
func readText(file string) ([]byte, error) {
	src, err := os.ReadFile(file)
	return bytes.ReplaceAll(src, []byte("\r\n"), []byte("\n")), err
}

const docsFlagHelp = "  --docs DIR   the docs folder (default: the first of docs, doc and documentation)\n"

func docsFolder(args []string, stdout, stderr io.Writer) int {
	c := cli.New("nudge explain docs-folder", `usage: nudge explain docs-folder [--docs DIR]

Print the docs folder of the project, relative to the current folder: the given folder, or else
the first of docs, doc and documentation that exists, or else docs. The other checks find the
folder the same way.

`+docsFlagHelp)
	docs := c.String("docs", "", "")
	pos, code, ok := c.Parse(args, stdout, stderr)
	if !ok {
		return code
	}
	if len(pos) > 0 {
		return c.UsageError(stderr, fmt.Sprintf("unexpected argument %q", pos[0]))
	}
	fmt.Fprintln(stdout, docsRoot(*docs))
	return 0
}
