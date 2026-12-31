// Package doctor checks a project's agent instruction files against the nudge kit (`nudge
// doctor`) and brings the kit copies of a project up to date (`nudge sync`). The kit content
// comes from the plugin; the binary takes its folder from --kit or NUDGE_KIT.
package doctor

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/is-equal/nudge/internal/contract"
	"github.com/is-equal/nudge/internal/skills/cli"
)

const (
	claudeCode  = "Claude Code"
	codex       = "Codex"
	antigravity = "Antigravity"
)

// toolFiles are the files that show that a project uses a tool. They count when the instruction
// file has no "Agent tools:" line, and a file of a tool that the line does not name is a warning.
// A project may use Codex without a .codex folder, so for Codex only the line is sure. To add a
// tool, add it here and in skills/setup/references/tools.md.
var toolFiles = map[string][]string{
	claudeCode:  {"CLAUDE.md", ".claude"},
	codex:       {".codex"},
	antigravity: {".agents/hooks.json", ".agents/rules.json", ".agents/skills.json", ".agents/agents.json", ".agents/plugins.json", "GEMINI.md"},
}

// toolNames are the keys of toolFiles, sorted.
var toolNames = slices.Sorted(maps.Keys(toolFiles))

// layout is where a project keeps its agent files. setup picks it from the tools of the project.
type layout struct {
	instructions, rules, skills string
	claudeOnly                  bool
}

var (
	// shared is for any tool, or more than one: neutral files that every tool reads, and links
	// for Claude Code.
	shared = layout{"AGENTS.md", ".agents/rules", ".agents/skills", false}
	// claudeOnly is for Claude Code alone: its own files, so the project has no second set of
	// folders.
	claudeOnly = layout{"CLAUDE.md", ".claude/rules", ".claude/skills", true}
)

// githubSkills is the skill folder of GitHub Copilot, which no layout writes but a project may have.
const githubSkills = ".github/skills"

// report is the list of findings, one line each, with the counts of errors and warnings.
type report struct {
	lines            []string
	errors, warnings int
}

func (r *report) ok(format string, a ...any)   { r.add("ok     ", format, a...) }
func (r *report) note(format string, a ...any) { r.add("note   ", format, a...) }

func (r *report) warn(format string, a ...any) {
	r.warnings++
	r.add("warn   ", format, a...)
}

func (r *report) error(format string, a ...any) {
	r.errors++
	r.add("error  ", format, a...)
}

func (r *report) add(kind, format string, a ...any) {
	r.lines = append(r.lines, kind+fmt.Sprintf(format, a...))
}

// detail adds an indented text, such as a diff, under the last finding.
func (r *report) detail(text string) {
	if text == "" {
		return
	}
	for _, line := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
		r.lines = append(r.lines, "         "+line)
	}
}

const doctorUsage = `usage: nudge doctor [ai] [PATH] [--changed] [--kit DIR]

Check a project's agent instruction files against the nudge kit. It never writes a file.

PATH is the project root (default: the current folder). Only the ai layer exists. Each finding is
one line that starts with ok, warn or error; the exit code is 1 when there is an error.
--changed also lists the agent files that git sees as changed, for the judgment checks.
--kit DIR is the kit root (default: $NUDGE_KIT, then the nudge plugin that Claude Code
installed); when none is found, the comparisons with the kit are skipped.

The checks of one agent tool run only when the project uses that tool: the line
"Agent tools: ..." in the instruction file names the tools; without the line, the tool files show
them.
`

// Main runs `nudge doctor`. It returns the exit code.
func Main(version string, args []string, stdout, stderr io.Writer) int {
	cmd := cli.New("nudge doctor", doctorUsage)
	changed := cmd.Bool("changed", false, "")
	kitDir := kitFlag(cmd)
	pos, code, ok := cmd.Parse(args, stdout, stderr)
	if !ok {
		return code
	}
	if len(pos) > 0 && pos[0] == "ai" {
		pos = pos[1:]
	}
	if len(pos) > 1 {
		return cmd.UsageError(stderr, "too many arguments")
	}
	path := "."
	if len(pos) == 1 {
		path = pos[0]
	}
	kit := openKit(stdout, version, *kitDir)
	root, err := filepath.Abs(path)
	if err != nil || !isDir(root) {
		fmt.Fprintf(stdout, "%s is not a folder\n", path)
		return 2
	}
	root = resolve(root)
	r := run(root, kit)
	fmt.Fprintf(stdout, "nudge doctor ai: %s\n%s\n", root, strings.Join(r.lines, "\n"))
	if *changed {
		if files, err := changedFiles(root); err != nil {
			fmt.Fprintln(stdout, "changed agent files: not a git repository")
		} else if len(files) == 0 {
			fmt.Fprintln(stdout, "changed agent files: none")
		} else {
			fmt.Fprintln(stdout, "changed agent files:\n  "+strings.Join(files, "\n  "))
		}
	}
	fmt.Fprintf(stdout, "%d errors, %d warnings\n", r.errors, r.warnings)
	if r.errors > 0 {
		return 1
	}
	return 0
}

// kitFlag adds --kit, whose default is $NUDGE_KIT. openKit looks for the installed plugin when
// both are empty.
func kitFlag(cmd *cli.Command) *string {
	return cmd.String("kit", os.Getenv("NUDGE_KIT"), "")
}

// openKit returns the kit root, or "" when dir is empty or holds no kit templates. When the kit's
// plugin.json has a higher version than the binary, it first prints one line with the command
// that updates the binary the way it was installed: a warning for a major or minor release,
// which can bring commands the kit uses, and a note for a patch release, which only fixes bugs.
// A "dev" build never warns.
func openKit(w io.Writer, version, dir string) string {
	if dir == "" {
		if dir = installedKit(version); dir == "" {
			return ""
		}
		fmt.Fprintf(w, "note kit: %s, the installed plugin; pass --kit or set NUDGE_KIT for another\n", dir)
	}
	kit, err := filepath.Abs(dir)
	if err != nil || !isFile(filepath.Join(kit, "templates", "AGENTS.md")) ||
		!isFile(filepath.Join(kit, "templates", "rules", "agent-instructions.md")) {
		return ""
	}
	var manifest struct{ Version string }
	data, err := os.ReadFile(filepath.Join(kit, "plugin.json"))
	have, origin := contract.Describe(version)
	if err == nil && json.Unmarshal(data, &manifest) == nil {
		switch {
		case contract.OlderMinor(have, manifest.Version):
			fmt.Fprintf(w, "warn nudge %s is older than the kit %s; run %s\n", have, manifest.Version,
				contract.UpdateCommand("nudge", origin, manifest.Version))
		case contract.Older(have, manifest.Version):
			fmt.Fprintf(w, "note nudge %s is a patch behind the kit %s, which only fixes bugs; to update, run %s\n", have, manifest.Version,
				contract.UpdateCommand("nudge", origin, manifest.Version))
		}
	}
	return resolve(kit)
}

// installedKit finds the nudge plugin that Claude Code installed, in the plugin cache of its
// config folder, so a person who runs the doctor by hand gets the comparisons with the kit
// without a flag. It prefers the version of the binary, and takes the newest otherwise. Other
// agent tools keep their plugins elsewhere, and there --kit or NUDGE_KIT names the kit.
func installedKit(version string) string {
	base := os.Getenv("CLAUDE_CONFIG_DIR")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		base = filepath.Join(home, ".claude")
	}
	found, _ := filepath.Glob(filepath.Join(base, "plugins", "cache", "*", "nudge", "*"))
	have, _ := contract.Describe(version)
	best := ""
	for _, dir := range found {
		if !isFile(filepath.Join(dir, "templates", "AGENTS.md")) || !isFile(filepath.Join(dir, "templates", "rules", "agent-instructions.md")) {
			continue
		}
		if filepath.Base(dir) == have {
			return dir
		}
		if best == "" || contract.Older(filepath.Base(best), filepath.Base(dir)) {
			best = dir
		}
	}
	return best
}

// git runs git in dir, with stdin as its input. --no-optional-locks keeps `git status` from
// refreshing .git/index, so the doctor writes nothing. It returns stdout, and an error when git
// fails.
func git(dir, stdin string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"--no-optional-locks", "-C", dir}, args...)...)
	cmd.Stdin = strings.NewReader(stdin)
	var out bytes.Buffer
	cmd.Stdout = &out
	err := cmd.Run()
	return out.String(), err
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func isFile(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.Mode().IsRegular()
}

func isDir(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

func isLink(p string) bool {
	info, err := os.Lstat(p)
	return err == nil && info.Mode()&os.ModeSymlink != 0
}

// resolve returns p absolute, with its links followed when it exists.
func resolve(p string) string {
	if real, err := filepath.EvalSymlinks(p); err == nil {
		p = real
	}
	abs, _ := filepath.Abs(p)
	return abs
}

// inside reports whether p is root or lies under it.
func inside(p, root string) bool {
	rel, err := filepath.Rel(root, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// mdFiles returns the .md files of a folder, sorted.
func mdFiles(dir string) []string {
	matches, _ := filepath.Glob(filepath.Join(dir, "*.md"))
	return slices.DeleteFunc(matches, func(m string) bool { return !isFile(m) })
}
