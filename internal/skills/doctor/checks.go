package doctor

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/is-equal/nudge/internal/skills/markdown"
	"github.com/is-equal/nudge/internal/textdiff"
)

const maxLines = 200 // Claude Code's memory docs advise CLAUDE.md files under 200 lines.

var (
	toolTerms = []string{"AskUserQuestion", "TodoWrite", "subagent_type", "ExitPlanMode", "ultrathink",
		"--dangerously-skip-permissions", "$ARGUMENTS", "CLAUDE_PROJECT_DIR"}
	agentFile  = regexp.MustCompile(`^(AGENTS\.md|CLAUDE\.md|GEMINI\.md|HANDOFF\.md|\.agents/|\.claude/)`)
	toolLine   = regexp.MustCompile(`(?m)^Agent tools: *(.*?)\.?\s*$`)
	linkRe     = regexp.MustCompile(`\]\(([^)\s]+)\)`)
	codeRe     = regexp.MustCompile("`([^`]+)`")
	commentRe  = regexp.MustCompile(`(?s)<!--.*?-->`)
	makeTarget = regexp.MustCompile(`(?m)^([^:#=\s][^:=\n]*):([^=]|$)`)
	triggers   = []string{"always_on", "model_decision", "glob", "manual"}
)

// checker holds the project and the report of one doctor run. Each file is read once.
type checker struct {
	report
	root    string
	layout  layout
	doc     *doc // the instruction file
	files   map[string]string
	fields  map[string]parsed // the frontmatter of each rule
	ignored map[string]bool   // the skill folders and links that git ignores
}

// path returns the absolute path of a slash path relative to the project root.
func (c *checker) path(rel string) string { return filepath.Join(c.root, filepath.FromSlash(rel)) }

// read returns a file with LF line ends, or reports why it cannot be read.
func (c *checker) read(p string) string {
	text, ok := c.files[p]
	if !ok {
		data, err := os.ReadFile(p)
		if err != nil {
			c.error("%s: %v", c.rel(p), err)
		}
		text = strings.ReplaceAll(string(data), "\r\n", "\n")
		c.files[p] = text
	}
	return text
}

type parsed struct {
	fields   map[string]any
	problems []problem
}

// frontmatter returns the frontmatter of a rule file, parsed once.
func (c *checker) frontmatter(p string) parsed {
	f, ok := c.fields[p]
	if !ok {
		f.fields, f.problems, _ = frontmatter(c.read(p))
		c.fields[p] = f
	}
	return f
}

func (c *checker) rel(p string) string {
	if rel, err := filepath.Rel(c.root, p); err == nil {
		return filepath.ToSlash(rel)
	}
	return p
}

// findLayout returns the layout of a project that uses nudge and its instruction file, or nil.
// Only a nudge marker shows the layout, because another tool may own a plain AGENTS.md.
func findLayout(root string, read func(string) (string, error)) (*layout, *doc, error) {
	for _, l := range []layout{shared, claudeOnly} {
		path := filepath.Join(root, l.instructions)
		if !isFile(path) {
			continue
		}
		text, err := read(path)
		if err != nil {
			return nil, nil, err
		}
		if d := parseDoc(text); d.hasMarker() {
			return &l, d, nil
		}
	}
	return nil, nil, nil
}

// agentTools returns the tools that the "Agent tools:" line names, or else the ones whose files
// the project has, and whether the line is there. The Claude-only layout means Claude Code.
func (c *checker) agentTools() ([]string, bool) {
	if m := toolLine.FindStringSubmatch(c.doc.text); m != nil {
		var tools []string
		for _, name := range strings.Split(m[1], ",") {
			if name = strings.TrimSpace(name); name != "" {
				tools = append(tools, name)
			}
		}
		slices.Sort(tools)
		return slices.Compact(tools), true
	}
	if c.layout.claudeOnly {
		return []string{claudeCode}, false
	}
	var tools []string
	for _, tool := range toolNames {
		if c.toolFile(tool) != "" {
			tools = append(tools, tool)
		}
	}
	return tools, false
}

// toolFile returns the first file of the tool that the project has, or "".
func (c *checker) toolFile(tool string) string {
	for _, f := range toolFiles[tool] {
		if exists(c.path(f)) {
			return f
		}
	}
	return ""
}

func (c *checker) checkTools(tools []string, recorded bool) {
	name := c.layout.instructions
	if !recorded {
		shown := strings.Join(tools, ", ")
		if shown == "" {
			shown = "none"
		}
		c.note(`%s has no "Agent tools:" line; the files show: %s`, name, shown)
		return
	}
	var unknown []string
	for _, t := range tools {
		if _, ok := toolFiles[t]; !ok {
			unknown = append(unknown, t)
		}
	}
	if len(unknown) > 0 {
		c.warn("%s: Agent tools names %s, which the kit does not know", name, strings.Join(unknown, ", "))
	}
	if c.layout.claudeOnly && !slices.Equal(tools, []string{claudeCode}) {
		c.error("%s: Agent tools names more than Claude Code, but the project has the Claude-only layout; "+
			"run the setup skill to move it to AGENTS.md and .agents/", name)
	}
	for _, tool := range toolNames {
		if f := c.toolFile(tool); f != "" && !slices.Contains(tools, tool) && !c.layout.claudeOnly {
			c.warn("%s exists, but Agent tools does not name %s", f, tool)
		}
	}
	c.ok("%s: agent tools %s", name, strings.Join(tools, ", "))
}

// checkBlocks reports the kit blocks of the instruction file, and the blocks the kit lacks.
func (c *checker) checkBlocks(copies []kitCopy) {
	name := c.layout.instructions
	inKit := map[string]bool{}
	for _, k := range copies {
		if k.rule {
			continue
		}
		inKit[k.name] = true
		switch {
		case k.state == duplicate:
			c.error("%s: kit block %s appears %d times; keep one", name, k.name, k.count)
		case k.state == missing && c.doc.unclosed == k.name:
			c.error("%s: kit block %s has no end marker; copy it from the kit template", name, k.name)
			c.detail(k.want)
		case k.state == missing:
			c.error("%s: kit block %s is missing; copy it from the kit template", name, k.name)
			c.detail(k.want)
		case k.state == same:
			c.ok("%s: kit block %s v%d", name, k.name, k.kit.version)
		case k.mine.version != k.kit.version:
			c.error("%s: kit block %s is v%d, the kit has v%d; run the update skill", name, k.name, k.mine.version, k.kit.version)
			c.detail(string(textdiff.Diff(name, []byte(k.have), "kit/"+k.from, []byte(k.want))))
		default:
			c.error("%s: kit block %s differs from the kit; run the update skill", name, k.name)
			c.detail(string(textdiff.Diff(name, []byte(k.have), "kit/"+k.from, []byte(k.want))))
		}
	}
	for _, b := range c.doc.blocks {
		if !inKit[b.id] {
			inKit[b.id] = true
			c.warn("%s: block %s is not in the kit template", name, b.id)
		}
	}
}

// checkToolLines warns about lines on an MCP server of the kit that are not in the server's kit
// block: the doctor cannot compare them with the kit, so they stay as they are when the kit's
// lines change. The block tools-git holds the lines of git-mcp, and so on.
func (c *checker) checkToolLines(tools []block) {
	have := map[string]bool{}
	for _, b := range c.doc.blocks {
		have[b.id] = true
	}
	for _, b := range tools {
		server := strings.TrimPrefix(b.id, "tools-") + "-mcp"
		if have[b.id] {
			continue
		}
		for i, line := range c.doc.lines {
			if strings.Contains(line, server) && !c.doc.inBlock(i+1) && !c.doc.page.Code[i+1] {
				c.warn("%s:%d: lines about %s outside the kit block %s, so they do not follow the kit; "+
					"run the update skill to replace them with the block of %s", c.layout.instructions, i+1, server, b.id, kitTools)
				break
			}
		}
	}
}

// checkGenericRules reports the generic rules of the project against the kit's.
func (c *checker) checkGenericRules(copies []kitCopy) {
	for _, k := range copies {
		switch {
		case !k.rule:
		case k.state == missing:
			c.warn("%s: the kit rule is not in the project; run the update skill", k.name)
		case k.state == same:
			c.ok("%s: same as the kit", k.name)
		default:
			c.error("%s: differs from the kit (an older kit copy: run the update skill; a local edit: move the "+
				"project line to the project instructions or a project rule)", k.name)
			c.detail(string(textdiff.Diff(k.name, []byte(k.have), "kit/templates/rules/"+filepath.Base(k.name), []byte(k.want))))
		}
	}
}

func (c *checker) checkSections(template *doc) {
	name := c.layout.instructions
	for _, title := range template.projectSections() {
		body, ok := c.doc.section(title)
		switch {
		case !ok:
			c.error(`%s: section "## %s" is missing`, name, title)
		case strings.TrimSpace(commentRe.ReplaceAllString(body, "")) == "":
			c.warn(`%s: section "## %s" is empty or has only the template guidance`, name, title)
		default:
			c.ok(`%s: section "## %s"`, name, title)
		}
	}
}

type ruleRow struct{ files, target string }

// ruleTable returns the rows of the Rule files section: the files cell and the link target.
func ruleTable(d *doc) []ruleRow {
	body, _ := d.section("Rule files")
	var rows []ruleRow
	for _, line := range strings.Split(body, "\n") {
		cells := strings.Split(strings.Trim(strings.TrimSpace(line), "|"), "|")
		if len(cells) < 2 || strings.Trim(cells[0], "-: ") == "" {
			continue
		}
		if m := linkRe.FindStringSubmatch(cells[1]); m != nil {
			rows = append(rows, ruleRow{strings.TrimSpace(cells[0]), m[1]})
		}
	}
	return rows
}

// codeSpans returns the `code` spans of a text.
func codeSpans(text string) []string {
	var out []string
	for _, m := range codeRe.FindAllStringSubmatch(text, -1) {
		out = append(out, m[1])
	}
	return out
}

func (c *checker) checkRuleTable() {
	name := c.layout.instructions
	listed := map[string]bool{}
	for _, row := range ruleTable(c.doc) {
		path := resolve(c.path(row.target))
		listed[path] = true
		if !isFile(path) {
			c.error("%s: Rule files names %s, which does not exist", name, row.target)
			continue
		}
		paths := slices.Compact(slices.Sorted(slices.Values(rulePaths(c.frontmatter(path).fields))))
		named := slices.Compact(slices.Sorted(slices.Values(codeSpans(row.files))))
		switch {
		case len(paths) > 0 && !slices.Equal(named, paths):
			c.error("%s: Rule files row of %s names %s, its paths: is %s", name, row.target,
				strings.Join(named, ", "), strings.Join(paths, ", "))
		case len(paths) == 0 && len(named) > 0:
			c.warn("%s: Rule files row of %s names files, but the rule has no paths:", name, row.target)
		default:
			c.ok("%s: Rule files row of %s", name, row.target)
		}
	}
	for _, rule := range mdFiles(c.path(c.layout.rules)) {
		if !listed[resolve(rule)] {
			c.error("%s: Rule files has no row for %s", name, c.rel(rule))
		}
	}
}

// checkRuleFrontmatter checks that each rule's frontmatter parses, and its trigger and
// description for Antigravity, which drops a rule without a known trigger; the other tools
// ignore both fields.
func (c *checker) checkRuleFrontmatter(withAntigravity bool) {
	for _, rule := range mdFiles(c.path(c.layout.rules)) {
		name := c.rel(rule)
		f := c.frontmatter(rule)
		fields, problems := f.fields, f.problems
		for _, p := range problems {
			if p.warn {
				c.warn("%s: %s", name, p.text)
			} else {
				c.error("%s: %s", name, p.text)
			}
		}
		if !withAntigravity || (fields == nil && len(problems) > 0) {
			continue
		}
		trigger, _ := fields["trigger"].(string)
		description, _ := fields["description"].(string)
		switch {
		case fields["trigger"] == nil:
			c.error("%s: no trigger; use model_decision, or always_on for a rule without paths:", name)
			continue
		case !slices.Contains(triggers, trigger):
			c.error("%s: trigger is %q; use model_decision, or always_on for a rule without paths:", name, fmt.Sprint(fields["trigger"]))
			continue
		case trigger == "glob":
			c.warn("%s: trigger: glob is not loaded by some tools; prefer model_decision", name)
		}
		switch {
		case trigger == "model_decision" && description == "":
			c.error("%s: trigger: model_decision needs a description", name)
		case description == "":
			c.warn("%s: no description", name)
		case len(problems) == 0:
			c.ok("%s: trigger %s and description", name, trigger)
		}
	}
}

// npmScripts returns the script names of the root package.json, or nil without one.
func (c *checker) npmScripts() map[string]any {
	data, err := os.ReadFile(c.path("package.json"))
	var manifest map[string]any
	if err != nil || json.Unmarshal(data, &manifest) != nil || manifest == nil {
		return nil
	}
	if scripts, ok := manifest["scripts"].(map[string]any); ok {
		return scripts
	}
	return map[string]any{}
}

// npmScript returns X for `npm run X`, `pnpm run X`, `yarn run X`, `npm test` or `npm start`.
func npmScript(words []string) string {
	if len(words) < 2 || !slices.Contains([]string{"npm", "pnpm", "yarn"}, words[0]) {
		return ""
	}
	if words[1] == "run" && len(words) > 2 {
		return words[2]
	}
	if words[1] == "test" || words[1] == "start" {
		return words[1]
	}
	return ""
}

// checkCommands checks that the commands of the Checks section exist: a make target, an npm
// script or a script path.
func (c *checker) checkCommands() {
	name := c.layout.instructions
	body, ok := c.doc.section("Checks")
	if !ok {
		return
	}
	makefile := isFile(c.path("Makefile"))
	targets := map[string]bool{}
	if makefile {
		for _, m := range makeTarget.FindAllStringSubmatch(c.read(c.path("Makefile")), -1) {
			for _, t := range strings.Fields(m[1]) {
				targets[t] = true
			}
		}
	}
	scripts := c.npmScripts()
	seen := map[string]bool{}
	for _, span := range codeSpans(body) {
		words := strings.Fields(span)
		if len(words) == 0 || seen[span] {
			continue
		}
		seen[span] = true
		if script := npmScript(words); script != "" && scripts != nil {
			if _, ok := scripts[script]; ok {
				c.ok("%s: check `%s`", name, span)
			} else {
				c.error("%s: check `%s`: package.json has no script %s", name, span, script)
			}
			continue
		}
		if words[0] == "make" && len(words) > 1 && makefile {
			if target := words[1]; strings.HasPrefix(target, "-") || strings.Contains(target, "=") {
				continue
			} else if targets[target] {
				c.ok("%s: check `%s`", name, span)
			} else {
				c.error("%s: check `%s`: the Makefile has no target %s", name, span, target)
			}
			continue
		}
		first := words[0]
		if !strings.Contains(first, "/") || strings.ContainsAny(first, "*?<>$") || strings.Contains(first, "...") ||
			strings.Contains(first, "://") || seen["path:"+first] {
			continue
		}
		seen["path:"+first] = true
		if exists(c.path(first)) {
			c.ok("%s: check `%s` exists", name, first)
		} else {
			c.error("%s: check `%s` does not exist", name, first)
		}
	}
}

// links returns the local link targets of a Markdown text, without #fragments.
func links(text string) []string {
	var out []string
	for _, l := range markdown.Parse([]byte(text)).Links {
		target, _, _ := strings.Cut(l.Dest, "#")
		if target != "" && !strings.Contains(target, "://") && !strings.HasPrefix(target, "mailto:") {
			out = append(out, target)
		}
	}
	return out
}

func (c *checker) checkLinks(files []string) {
	broken := 0
	for _, path := range files {
		for _, target := range links(c.read(path)) {
			full := filepath.FromSlash(target)
			if !filepath.IsAbs(full) {
				full = filepath.Join(filepath.Dir(path), full)
			}
			if !exists(full) {
				broken++
				c.error("%s: broken link %s", c.rel(path), target)
			}
		}
	}
	if broken == 0 {
		c.ok("links in the instructions and the rule files (%d files)", len(files))
	}
}

// checkClaude checks the shared layout's CLAUDE.md and links, because Claude Code reads only its
// own files.
func (c *checker) checkClaude() {
	claude := c.path(claudeOnly.instructions)
	switch {
	case !isFile(claude):
		c.error("CLAUDE.md is missing; Claude Code needs it with the line @AGENTS.md")
	case resolve(claude) == resolve(c.path(shared.instructions)):
		c.ok("CLAUDE.md links to AGENTS.md")
	case slices.Contains(strings.Split(c.read(claude), "\n"), "@AGENTS.md"):
		c.ok("CLAUDE.md imports AGENTS.md")
	default:
		c.error("CLAUDE.md does not import AGENTS.md; add a line @AGENTS.md")
	}
	link := c.path(claudeOnly.rules)
	if !exists(link) && !isLink(link) {
		return
	}
	if isLink(link) && resolve(link) == resolve(c.path(shared.rules)) {
		c.ok("%s links to %s", claudeOnly.rules, shared.rules)
	} else {
		c.error("%s is not a link to ../%s", claudeOnly.rules, filepath.Base(shared.rules))
	}
}

// entries returns the entries of a project folder as slash paths relative to the project.
func (c *checker) entries(dir string) []string {
	list, _ := os.ReadDir(c.path(dir))
	var out []string
	for _, e := range list {
		out = append(out, dir+"/"+e.Name())
	}
	return out
}

// isIgnored reports whether git ignores an entry of a skill folder. One git call answers for all
// of them.
func (c *checker) isIgnored(rel string) bool {
	if c.ignored == nil {
		c.ignored = map[string]bool{}
		var paths []string
		for _, dir := range []string{shared.skills, claudeOnly.skills, githubSkills} {
			paths = append(paths, c.entries(dir)...)
		}
		if len(paths) > 0 {
			out, _ := git(c.root, strings.Join(paths, "\x00")+"\x00", "check-ignore", "--stdin", "-z")
			for _, p := range strings.Split(out, "\x00") {
				c.ignored[p] = true
			}
		}
	}
	return c.ignored[rel]
}

// checkSkills checks each skill folder of the project once against the Agent Skills format.
// Skills that git ignores are installed ones, not the project's.
func (c *checker) checkSkills() {
	var folders []string
	seen, ignored := map[string]bool{}, 0
	for _, base := range []string{shared.skills, claudeOnly.skills, githubSkills} {
		for _, f := range c.entries(base) {
			if real := resolve(c.path(f)); isDir(real) && !seen[real] {
				seen[real] = true
				if c.isIgnored(f) {
					ignored++
				} else {
					folders = append(folders, f)
				}
			}
		}
	}
	if ignored > 0 {
		c.note("skipped %d skills that git ignores (installed, not the project's)", ignored)
	}
	for _, name := range folders {
		errors, warnings := checkSkill(c.path(name))
		for _, e := range errors {
			c.error("%s: %s", name, e)
		}
		if len(errors) == 0 {
			c.ok("%s: Agent Skills format", name)
		}
		for _, w := range warnings {
			c.warn("%s: %s", name, w)
		}
	}
}

// checkClaudeSkills checks that Claude Code sees each project skill through a link, because it
// reads only its own skill folder.
func (c *checker) checkClaudeSkills() {
	source, target := shared.skills, claudeOnly.skills
	if isLink(c.path(target)) {
		if isDir(c.path(source)) && resolve(c.path(target)) == resolve(c.path(source)) {
			c.warn("%s links to the whole %s folder; it works but Claude Code does not document it; "+
				"prefer one link per skill", target, source)
		} else {
			c.error("%s is a link, but not to %s", target, source)
		}
		return
	}
	for _, folder := range c.entries(source) {
		if !isDir(c.path(folder)) || c.isIgnored(folder) {
			continue
		}
		name := target + "/" + filepath.Base(folder)
		link := c.path(name)
		switch {
		case isLink(link) && resolve(link) == resolve(c.path(folder)):
			c.ok("%s links to %s", name, folder)
		case isLink(link):
			dest, _ := os.Readlink(link)
			c.error("%s links to %s, not to %s", name, dest, folder)
		case exists(link):
			c.error("%s is a copy of a skill, which goes stale; replace it with a link: rm -r %s && ln -s ../../%s %s",
				name, name, folder, name)
		default:
			c.warn("%s is missing, so Claude Code does not see the skill; mkdir -p %s && ln -s ../../%s %s",
				name, target, folder, name)
		}
	}
	for _, name := range c.entries(target) {
		if !isLink(c.path(name)) && !exists(c.path(source+"/"+filepath.Base(name))) && !c.isIgnored(name) {
			c.warn("%s: keep skills in %s and link them here", name, source)
		}
	}
}

// checkHandoff checks that the project's own ignore files ignore HANDOFF.md, so every clone does.
func (c *checker) checkHandoff() {
	out, err := git(c.root, "", "rev-parse", "--show-toplevel")
	if err != nil {
		c.warn("HANDOFF.md: not a git repository, so the ignore line was not checked")
		return
	}
	top := resolve(strings.TrimSpace(out))
	out, err = git(c.root, "", "check-ignore", "-v", "--no-index", "HANDOFF.md")
	if err != nil {
		c.error("HANDOFF.md is not ignored; add the line HANDOFF.md to the .gitignore")
		return
	}
	source, _, _ := strings.Cut(out, ":")
	if home, _ := os.UserHomeDir(); strings.HasPrefix(source, "~/") {
		source = filepath.Join(home, source[2:])
	}
	if !filepath.IsAbs(source) {
		source = filepath.Join(top, source)
	}
	if real := resolve(source); inside(real, top) && !inside(real, filepath.Join(top, ".git")) {
		c.ok("HANDOFF.md is ignored by git")
	} else {
		c.error("HANDOFF.md is ignored only by %s; add the line HANDOFF.md to the project's .gitignore", source)
	}
}

func (c *checker) checkSizeAndTerms() {
	name := c.layout.instructions
	lines := strings.Split(strings.TrimSuffix(c.doc.text, "\n"), "\n")
	if c.doc.text == "" {
		lines = nil
	}
	if len(lines) > maxLines {
		c.warn("%s: %d lines; Claude Code advises under %d; move details to docs or path-scoped rules",
			name, len(lines), maxLines)
	} else {
		c.ok("%s: %d lines", name, len(lines))
	}
	if c.layout.claudeOnly {
		return
	}
	for i, line := range lines {
		for _, term := range toolTerms {
			if strings.Contains(line, term) {
				c.warn("%s:%d: %s is a feature of one tool; move it to that tool's file", name, i+1, term)
			}
		}
	}
}

// changedFiles returns the changed agent files under root, relative to root, or an error outside
// git.
func changedFiles(root string) ([]string, error) {
	prefix, err := git(root, "", "rev-parse", "--show-prefix")
	if err != nil {
		return nil, err
	}
	out, err := git(root, "", "status", "--porcelain", "-z", "--untracked-files=all", "--", ".")
	if err != nil {
		return nil, err
	}
	var names []string
	entries := strings.Split(out, "\x00")
	for i := 0; i < len(entries); i++ {
		entry := entries[i]
		if len(entry) < 4 {
			continue
		}
		if entry[0] == 'R' || entry[0] == 'C' {
			i++ // A rename entry is followed by its old path.
		}
		if name := strings.TrimPrefix(entry[3:], strings.TrimSpace(prefix)); agentFile.MatchString(name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names, nil
}

// run checks the project at root (absolute, links resolved) against the kit at kit ("" without
// a kit).
func run(root, kit string) *report {
	c := &checker{root: root, files: map[string]string{}, fields: map[string]parsed{}}
	l, d, _ := findLayout(root, func(p string) (string, error) { return c.read(p), nil })
	if l == nil {
		c.error("neither AGENTS.md nor CLAUDE.md has nudge blocks; use the setup skill")
		return &c.report
	}
	c.layout, c.doc = *l, d
	tools, recorded := c.agentTools()
	if l.claudeOnly {
		c.note("layout: Claude-only (CLAUDE.md, .claude/)")
	} else {
		c.note("layout: shared (AGENTS.md, .agents/)")
	}
	c.checkTools(tools, recorded)
	var copies []kitCopy
	if kit == "" {
		c.note("kit not found; skipped the comparisons with the kit (pass --kit or set NUDGE_KIT)")
	} else {
		template := parseDoc(c.read(filepath.Join(kit, "templates", "AGENTS.md")))
		copies, _ = compareKit(c.doc, template, root, l.rules, kit, func(p string) (string, error) { return c.read(p), nil })
		c.checkBlocks(copies)
		c.checkToolLines(toolBlocks(kit, func(p string) (string, error) { return c.read(p), nil }))
		c.checkSections(template)
	}
	c.checkRuleTable()
	// Without a record, a tool may hide behind no file, so the Antigravity checks run. The
	// Claude-only layout means Claude Code alone.
	c.checkRuleFrontmatter(slices.Contains(tools, antigravity) || (!recorded && !l.claudeOnly))
	c.checkGenericRules(copies)
	c.checkCommands()
	c.checkLinks(append([]string{c.path(l.instructions)}, mdFiles(c.path(l.rules))...))
	if slices.Contains(tools, claudeCode) && !l.claudeOnly {
		c.checkClaude()
		c.checkClaudeSkills()
	}
	if slices.Contains(tools, claudeCode) || l.claudeOnly {
		c.checkClaudeDeny()
	}
	c.checkSkills()
	c.checkHandoff()
	c.checkOldCopies()
	c.checkSizeAndTerms()
	return &c.report
}
