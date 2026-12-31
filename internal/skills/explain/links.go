package explain

import (
	"bytes"
	"cmp"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/is-equal/nudge/internal/pathglob"
	"github.com/is-equal/nudge/internal/skills/cli"
	"github.com/is-equal/nudge/internal/skills/markdown"
)

const linksUsage = `usage: nudge explain check-links [--docs DIR] [--baseline FILE] [--roots DIR] [--names DIR] [--section-words WORD] [--exclude-path GLOB]

Check the links and anchors to the docs from the docs, code comments and agent files.

Run it from the repository root. It checks Markdown links and images, bare paths to .md and .svg
files, #anchors, and quoted section names (a path, then 'section "Name"'). It reads the files
that git tracks or does not ignore. It lists every broken reference as FILE:LINE: REFERENCE:
PROBLEM and keeps no exception: the agent judges each one, because an example path, a page
planned on purpose or a file that must never change is not a defect. In CI, leave files with
example paths or test data out with --exclude-path. Code blocks of .md and .mdx files are not
checked, and neither are the links of an .mdx file, because a site resolves them as routes.
Exit code 1 means at least one broken reference.

` + docsFlagHelp + `  --baseline FILE
               a file of the project with the broken references that are already known: the
               output of an earlier run. The run then lists only the new ones, and each known
               one that is gone as "gone: LINE". A known reference stays known when only its
               line number changes. Exit code 1 then means a new broken reference. To write
               the file again, run without --baseline and with --exclude-path FILE.
  --roots DIR  a folder where a bare path like area/page.md is also looked up
               (default: the docs folder)
  --names DIR  a folder whose files a bare name like page.md can mean (default: the docs folder);
               the rule folders .claude/rules and .agents/rules are always added
  --section-words WORD
               a word between a path and a quoted section name, in the languages of the docs
               (default: section)
  --exclude-path GLOB
               files whose references are not checked, in gitignore style, such as tests with
               example paths or applied database migrations; they still count as targets
The last four can be given more than once, or with values separated by commas.
`

// Text files that can hold a reference to a doc: docs, code, config and build files.
var checkedFile = regexp.MustCompile(`\.(md|markdown|mdx|rst|adoc|txt|go|kt|kts|java|scala|groovy|gradle|swift|m|mm|c|h|cc|cpp` +
	`|hpp|cs|fs|vb|rs|zig|py|rb|php|pl|lua|r|dart|ex|exs|erl|hs|clj|js|mjs|cjs|jsx|ts|tsx|vue` +
	`|svelte|html|css|scss|sh|bash|zsh|ps1|sql|proto|graphql|tf|hcl|toml|yaml|yml|json|xml` +
	`|properties|ini|cfg|conf|env|example)$|(^|/)(Dockerfile|Makefile|Containerfile)[^/]*$`)

// ruleDirs are the rule folders of the two layouts: a bare name like agent-instructions.md can
// mean a rule file.
var ruleDirs = []string{".claude/rules", ".agents/rules"}

// agentFiles are the instruction files of the agent tools. A bare name of one names a kind of
// file, as in "how to write AGENTS.md", and a project keeps only the files of its own layout, so a
// missing one is no broken reference. A link to one is still checked.
var agentFiles = map[string]bool{"AGENTS.md": true, "CLAUDE.md": true, "GEMINI.md": true}

var (
	htmlTag    = regexp.MustCompile(`<[^>]+>`)
	htmlAnchor = regexp.MustCompile(`<a (?:id|name)="([^"]+)"`)
	urlScheme  = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*:`)
)

// bareRe finds a path to a .md or .svg file, an optional #anchor and an optional quoted section
// name. The section name follows a section word (`page.md section "Name"`) or a comma after a
// path that is not in quotes (`page.md, "Name"`), because a quoted path and a quoted string in
// code are often two arguments, as in open("page.md", "r").
func bareRe(words []string) *regexp.Regexp {
	for i, w := range words {
		words[i] = regexp.QuoteMeta(w)
	}
	return regexp.MustCompile(`(?:^|[^A-Za-z0-9_./\-])([A-Za-z0-9_.\-]+(?:/[A-Za-z0-9_.\-]+)*\.(?:md|svg))` +
		"(#[^\\s)\\]`\"',;]+)?" +
		"(?:(?:[`'\"]?\\)?[,;]?\\s*(?:" + strings.Join(words, "|") + `)\s+|` + "`?\\)?[,;]\\s*)[\"“]([^\"”]+)[\"”])?")
}

// slug is GitHub's anchor for a heading: lower case, HTML tags dropped, spaces to '-', other
// punctuation removed.
func slug(heading string) string {
	var b strings.Builder
	for _, r := range htmlTag.ReplaceAllString(strings.ToLower(strings.TrimSpace(heading)), "") {
		switch {
		case r == ' ':
			b.WriteByte('-')
		case r == '-' || r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r):
			b.WriteRune(r)
		}
	}
	return b.String()
}

type finding struct {
	line      int
	ref, what string
}

// outputLine is a line of the output: the file, the line number and the rest.
var outputLine = regexp.MustCompile(`^(.+?):\d+: (.+)$`)

// baseline is the list of the known broken references of a --baseline file. A reference is known
// by its file, its text and its problem, without the line number, because the lines above it
// change. left counts the ones that the run has not found yet.
type baseline struct {
	lines []string
	left  map[string]int
}

func baselineKey(line string) string {
	if m := outputLine.FindStringSubmatch(line); m != nil {
		return m[1] + ": " + m[2]
	}
	return line
}

func readBaseline(file string) (*baseline, error) {
	src, err := readText(file)
	if err != nil {
		return nil, err
	}
	b := &baseline{left: map[string]int{}}
	for _, line := range strings.Split(string(src), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			b.lines = append(b.lines, line)
			b.left[baselineKey(line)]++
		}
	}
	return b, nil
}

// known reports whether the baseline has the reference, and counts it as found.
func (b *baseline) known(key string) bool {
	if b == nil || b.left[key] == 0 {
		return false
	}
	b.left[key]--
	return true
}

// gone returns the lines of the baseline that the run did not find.
func (b *baseline) gone() []string {
	var out []string
	for _, line := range b.lines {
		if key := baselineKey(line); b.left[key] > 0 {
			b.left[key]--
			out = append(out, line)
		}
	}
	return out
}

// page is what the checks need of a Markdown file: its anchors, its lower-case heading titles,
// its links and the lines inside code blocks.
type page struct {
	*markdown.Page
	anchors map[string]bool
	titles  []string
}

func parsePage(src []byte) *page {
	p := &page{Page: markdown.Parse(src), anchors: map[string]bool{}}
	seen := map[string]int{}
	for _, h := range p.Headings {
		p.titles = append(p.titles, strings.ToLower(strings.TrimSpace(strings.ReplaceAll(h.Text, "`", ""))))
		s := slug(h.Text)
		if seen[s] == 0 {
			p.anchors[s] = true
		} else {
			p.anchors[fmt.Sprintf("%s-%d", s, seen[s])] = true
		}
		seen[s]++
	}
	for _, m := range htmlAnchor.FindAllSubmatch(src, -1) {
		p.anchors[string(m[1])] = true
	}
	return p
}

type linkChecker struct {
	roots  []string
	bare   *regexp.Regexp
	byName map[string][]string
	docs   []string
	pages  map[string]*page
	exist  map[string]bool // the files of git, and each path looked up
}

func (c *linkChecker) page(file string) *page {
	if p, ok := c.pages[file]; ok {
		return p
	}
	src, _ := readText(file)
	p := parsePage(src)
	c.pages[file] = p
	return p
}

func (c *linkChecker) exists(p string) bool {
	e, ok := c.exist[p]
	if !ok {
		_, err := os.Stat(p)
		e = err == nil
		c.exist[p] = e
	}
	return e
}

// resolve returns the files that a bare path can mean; more than one when only the name is
// given.
func (c *linkChecker) resolve(p, base string) []string {
	cands := []string{p, path.Join(base, p)}
	for _, r := range c.roots {
		cands = append(cands, path.Join(r, p))
	}
	for _, cand := range cands {
		if c.exists(cand) {
			return []string{cand}
		}
	}
	if !strings.Contains(p, "/") {
		return c.byName[p]
	}
	var out []string
	for _, d := range c.docs {
		if strings.HasSuffix(d, "/"+p) {
			out = append(out, d)
		}
	}
	return out
}

func unescape(s string) string {
	if u, err := url.PathUnescape(s); err == nil {
		return u
	}
	return s
}

// has says whether one of the pages has the anchor, or a heading of the title.
func (c *linkChecker) has(pages []string, anchor, title string) bool {
	title = strings.ToLower(strings.TrimSpace(strings.ReplaceAll(title, "`", "")))
	for _, t := range pages {
		p := c.page(t)
		if anchor != "" && p.anchors[unescape(anchor)] {
			return true
		}
		for _, h := range p.titles {
			if title != "" && (h == title || strings.HasPrefix(h, title+" (")) {
				return true
			}
		}
	}
	return false
}

// markdownLinks checks the links and images of a Markdown file.
func (c *linkChecker) markdownLinks(file string) []finding {
	var out []finding
	for _, l := range c.page(file).Links {
		if l.Dest == "" || urlScheme.MatchString(l.Dest) {
			continue
		}
		p, anchor, _ := strings.Cut(l.Dest, "#")
		target := file
		if p != "" {
			target = path.Join(path.Dir(file), unescape(p))
		}
		switch {
		case !c.exists(target):
			out = append(out, finding{l.Line, l.Dest, "missing file"})
		case anchor != "" && strings.HasSuffix(target, ".md") && !c.has([]string{target}, anchor, ""):
			out = append(out, finding{l.Line, l.Dest, "missing anchor"})
		}
	}
	return out
}

// barePaths checks the bare paths of one line.
func (c *linkChecker) barePaths(line, base string, n int) []finding {
	var out []finding
	for _, m := range c.bare.FindAllStringSubmatchIndex(line, -1) {
		p := line[m[2]:m[3]]
		before, after := line[max(0, m[2]-2):m[2]], line[m[3]:min(len(line), m[3]+2)]
		// A path inside a Markdown link is checked as a link; a longer name (page.mdx, page.md.bak)
		// is no path.
		word := func(i int) bool {
			return i < len(after) && (unicode.IsLetter(rune(after[i])) || unicode.IsDigit(rune(after[i])) || after[i] == '_')
		}
		// A path after $ is built by a shell script at run time, as in $target/SKILL.md.
		if strings.HasSuffix(before, "](") || strings.HasPrefix(after, "](") || strings.HasSuffix(before, ">") ||
			strings.HasSuffix(before, "$") ||
			word(0) || strings.HasPrefix(after, ".") && word(1) {
			continue
		}
		targets := c.resolve(p, base)
		if len(targets) == 0 && agentFiles[p] {
			continue
		}
		if len(targets) == 0 {
			out = append(out, finding{n, p, "missing path"})
			continue
		}
		var pages []string
		for _, t := range targets {
			if strings.HasSuffix(t, ".md") {
				pages = append(pages, t)
			}
		}
		if len(pages) == 0 {
			continue
		}
		// A bare name like overview.md can mean several pages: one of them must match.
		if m[4] >= 0 && !c.has(pages, line[m[4]+1:m[5]], "") {
			out = append(out, finding{n, line[m[2]:m[5]], "missing anchor"})
		}
		if m[6] >= 0 && !c.has(pages, "", line[m[6]:m[7]]) {
			out = append(out, finding{n, fmt.Sprintf("%s section %q", p, line[m[6]:m[7]]), "missing section"})
		}
	}
	return out
}

// openFence matches the line that opens a fenced code block, also in a quote or a list item. After
// a backtick fence the rest of the line has no backtick, else it is inline code.
var openFence = regexp.MustCompile("^(?:\\s|>|[-*+]\\s|\\d+[.)]\\s)*(`{3,}[^`]*|~{3,}.*)$")

// fencedLines returns the lines of an MDX file that are inside fenced code blocks, counted from 1.
// A CommonMark parser is wrong there: it reads a fence right after a JSX tag as HTML, and indented
// JSX as an indented code block, which MDX does not have.
func fencedLines(src string) map[int]bool {
	code := map[int]bool{}
	fence := ""
	for i, line := range strings.Split(src, "\n") {
		line = strings.TrimRight(line, "\r")
		if fence == "" {
			if m := openFence.FindStringSubmatch(line); m != nil {
				fence = m[1][:len(m[1])-len(strings.TrimLeft(m[1], m[1][:1]))]
			}
			continue
		}
		mark := strings.TrimSpace(strings.TrimLeft(line, " \t>"))
		if len(mark) >= len(fence) && strings.Trim(mark, fence[:1]) == "" {
			fence = ""
			continue
		}
		code[i+1] = true
	}
	return code
}

// checkFile returns the broken references of one file, by line.
func (c *linkChecker) checkFile(file string) []finding {
	src, err := readText(file)
	if err != nil || bytes.IndexByte(src, 0) >= 0 {
		return nil
	}
	isMD := strings.HasSuffix(file, ".md")
	var code map[int]bool
	if strings.HasSuffix(file, ".mdx") {
		code = fencedLines(string(src))
	}
	if isMD {
		if _, ok := c.pages[file]; !ok {
			c.pages[file] = parsePage(src)
		}
		code = c.pages[file].Code
	}
	var out []finding
	for i, line := range strings.Split(string(src), "\n") {
		// The regex finds only paths ending in .md or .svg; most lines have neither.
		if !code[i+1] && (strings.Contains(line, ".md") || strings.Contains(line, ".svg")) {
			out = append(out, c.barePaths(line, path.Dir(file), i+1)...)
		}
	}
	if isMD {
		out = append(out, c.markdownLinks(file)...)
	}
	slices.SortStableFunc(out, func(a, b finding) int { return cmp.Compare(a.line, b.line) })
	return out
}

func checkLinks(args []string, stdout, stderr io.Writer) int {
	c := cli.New("nudge explain check-links", linksUsage)
	docsFlag := c.String("docs", "", "")
	baselineFlag := c.String("baseline", "", "")
	var roots, names, words, excludes cli.List
	c.Var(&roots, "roots", "")
	c.Var(&names, "names", "")
	c.Var(&words, "section-words", "")
	c.Var(&excludes, "exclude-path", "")
	pos, code, ok := c.Parse(args, stdout, stderr)
	if !ok {
		return code
	}
	if len(pos) > 0 {
		return c.UsageError(stderr, fmt.Sprintf("unexpected argument %q", pos[0]))
	}
	docs := docsRoot(*docsFlag)
	orDocs := func(l []string) []string {
		if len(l) == 0 {
			return []string{docs}
		}
		out := make([]string, len(l))
		for i, d := range l {
			out[i] = relPath(d)
		}
		return out
	}
	if len(words) == 0 {
		words = []string{"section"}
	}
	var skip []*pathglob.Glob
	for _, e := range excludes {
		g, err := pathglob.Compile(e)
		if err != nil || g == nil {
			return c.UsageError(stderr, fmt.Sprintf("--exclude-path %q: not a glob", e))
		}
		skip = append(skip, g)
	}
	var known *baseline
	baselineFile := ""
	if *baselineFlag != "" {
		var err error
		if known, err = readBaseline(*baselineFlag); err != nil {
			return c.UsageError(stderr, fmt.Sprintf("--baseline %q: %v", *baselineFlag, err))
		}
		baselineFile = relPath(*baselineFlag)
	}
	out, err := exec.Command("git", "ls-files", "-z", "-co", "--exclude-standard").Output()
	if err != nil {
		fmt.Fprintln(stderr, "nudge explain check-links: run it from the root of a git repository")
		return 1
	}
	lc := &linkChecker{roots: orDocs(roots), bare: bareRe(words), byName: map[string][]string{}, pages: map[string]*page{}, exist: map[string]bool{}}
	var files []string
	for _, f := range strings.Split(string(out), "\x00") {
		if st, err := os.Stat(f); f != "" && err == nil && st.Mode().IsRegular() {
			files = append(files, f)
			lc.exist[f] = true
		}
	}
	nameDirs := append(orDocs(names), ruleDirs...)
	for _, f := range files {
		if strings.HasPrefix(f, docs+"/") {
			lc.docs = append(lc.docs, f)
		}
		for _, d := range nameDirs {
			if strings.HasPrefix(f, d+"/") {
				lc.byName[path.Base(f)] = append(lc.byName[path.Base(f)], f)
				break
			}
		}
	}
	broken, fresh := 0, 0
	for _, f := range files {
		// The baseline holds broken references by design, so it is not checked itself.
		if !checkedFile.MatchString(f) || f == baselineFile || slices.ContainsFunc(skip, func(g *pathglob.Glob) bool { return g.Match(f) }) {
			continue
		}
		for _, b := range lc.checkFile(f) {
			broken++
			if known.known(f + ": " + b.ref + ": " + b.what) {
				continue
			}
			fmt.Fprintf(stdout, "%s:%d: %s: %s\n", f, b.line, b.ref, b.what)
			fresh++
		}
	}
	if known == nil {
		fmt.Fprintf(stderr, "%d broken\n", broken)
	} else {
		gone := known.gone()
		for _, line := range gone {
			fmt.Fprintf(stdout, "gone: %s\n", line)
		}
		fmt.Fprintf(stderr, "%d broken, %d new, %d gone\n", broken, fresh, len(gone))
	}
	if fresh > 0 {
		return 1
	}
	return 0
}
