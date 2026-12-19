// The checks that only the kit repository needs: the plugin manifests, the kit's own skills and
// the release version.

package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/is-equal/nudge/internal/skills/doctor"

	"github.com/is-equal/nudge/internal/contract"
)

const usage = `usage: go run ./scripts/check COMMAND

Commands:
  manifests                          the plugin manifests agree
  skills                             the kit's skills follow the Agent Skills spec
  version [--next [--notes FILE] | --write VERSION]
                                     the manifests carry the last released version; --next and
                                     --write compute and set the next one for the release
`

// Main runs one check from the repository root and returns the exit code.
func Main(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	switch args[0] {
	case "manifests":
		return reportAll(CheckManifests("."), stdout)
	case "skills":
		return doctor.CheckKitSkills(".", stdout, stderr)
	case "version":
		return versionMain(args[1:], stdout, stderr)
	case "-h", "--help":
		fmt.Fprint(stdout, usage)
		return 0
	}
	fmt.Fprintf(stderr, "unknown command %q\n\n%s", args[0], usage)
	return 2
}

func reportAll(problems []string, out io.Writer) int {
	for _, p := range problems {
		fmt.Fprintln(out, p)
	}
	if len(problems) > 0 {
		return 1
	}
	return 0
}

// The manifests that each agent tool reads in each plugin folder.
var plugins = []string{".", "plugins/nudge-filesystem", "plugins/nudge-git"}

var manifestFiles = []string{"plugin.json", ".claude-plugin/plugin.json"}

// The binary that each MCP plugin starts, and its MCP file of each tool: Claude Code reads
// .mcp.json, Codex and Antigravity with Agent Plugins read mcp.json, and native Antigravity reads
// mcp_config.json.
var servers = map[string]string{"plugins/nudge-filesystem": "filesystem-mcp", "plugins/nudge-git": "git-mcp"}

var mcpFiles = []string{".mcp.json", "mcp.json", "mcp_config.json"}

var marketplaces = []string{".claude-plugin/marketplace.json", ".agents/plugins/marketplace.json"}

// CheckManifests returns the problems of the plugin manifests under root:
//   - each plugin's manifests agree on name, version and description;
//   - every plugin has the same version, because the release carries the version of plugin.json;
//   - both marketplaces list every plugin;
//   - each MCP file of an MCP plugin starts only its server, by name from PATH, with
//     --expect-version and the lowest server version that the plugin needs, the same in its three
//     files (the version check keeps it at most the version that the commits release); the
//     Claude Code file also passes the project folder as --root.
func CheckManifests(root string) []string {
	var problems []string
	var names []string
	versions := map[string]string{}
	for _, folder := range plugins {
		var first map[string]any
		loaded := map[string]map[string]any{}
		for _, m := range manifestFiles {
			data, err := loadJSON(filepath.Join(root, folder, m))
			if err != nil {
				problems = append(problems, err.Error())
				continue
			}
			if first == nil {
				first = data
			}
			loaded[filepath.ToSlash(filepath.Join(folder, m))] = data
		}
		for _, field := range []string{"name", "version", "description"} {
			values := map[string]any{}
			for file, data := range loaded {
				values[file] = data[field]
			}
			if distinct(values) > 1 {
				problems = append(problems, fmt.Sprintf("%s differs: %v", field, values))
			}
		}
		if first != nil {
			name, _ := first["name"].(string)
			version, _ := first["version"].(string)
			names = append(names, name)
			versions[folder] = version
		}
	}
	if distinct(versions) > 1 {
		problems = append(problems, fmt.Sprintf("the plugins have different versions: %v", versions))
	}
	for _, path := range marketplaces {
		data, err := loadJSON(filepath.Join(root, path))
		if err != nil {
			problems = append(problems, err.Error())
			continue
		}
		var listed []string
		entries, _ := data["plugins"].([]any)
		for _, e := range entries {
			if entry, ok := e.(map[string]any); ok {
				if n, ok := entry["name"].(string); ok {
					listed = append(listed, n)
				}
			}
		}
		for _, n := range names {
			if !slices.Contains(listed, n) {
				problems = append(problems, fmt.Sprintf("%s does not list the plugin %s", path, n))
			}
		}
	}
	for _, folder := range []string{"plugins/nudge-filesystem", "plugins/nudge-git"} {
		server := servers[folder]
		expected := map[string]string{}
		for _, name := range mcpFiles {
			p, want := mcpProblems(root, folder, name, server)
			problems = append(problems, p...)
			expected[filepath.ToSlash(filepath.Join(folder, name))] = want
		}
		if distinct(expected) > 1 {
			problems = append(problems, fmt.Sprintf("the --expect-version of %s differs: %v", folder, expected))
		}
		for path, want := range expected {
			if _, ok := parseVersion(want); !ok {
				problems = append(problems, fmt.Sprintf("%s must pass --expect-version MAJOR.MINOR.PATCH, got %q", path, want))
			}
		}
	}
	return problems
}

// mcpProblems returns the problems of one MCP file and the server version it expects.
func mcpProblems(root, folder, name, server string) ([]string, string) {
	path := filepath.ToSlash(filepath.Join(folder, name))
	data, err := loadJSON(filepath.Join(root, folder, name))
	if err != nil {
		return []string{err.Error()}, ""
	}
	entries, _ := data["mcpServers"].(map[string]any)
	if len(entries) != 1 {
		return []string{fmt.Sprintf("%s must declare one server, got %d", path, len(entries))}, ""
	}
	var problems []string
	want := ""
	for _, e := range entries {
		entry, _ := e.(map[string]any)
		if cmd, _ := entry["command"].(string); cmd != server {
			problems = append(problems, fmt.Sprintf("%s must start %s from PATH, got command %q", path, server, cmd))
		}
		var args []string
		raw, _ := entry["args"].([]any)
		for _, a := range raw {
			s, _ := a.(string)
			args = append(args, s)
		}
		want = valueOf(args, "--expect-version")
		if name == ".mcp.json" && !hasPair(args, "--root", "${CLAUDE_PROJECT_DIR}") {
			problems = append(problems, fmt.Sprintf("%s must pass --root ${CLAUDE_PROJECT_DIR}, got %v", path, args))
		}
	}
	return problems, want
}

// expectedServers maps each MCP file of the plugins that exists to the server version it expects.
// The manifests check reports the files that are missing or malformed.
func expectedServers(root string) map[string]string {
	out := map[string]string{}
	for folder, server := range servers {
		for _, name := range mcpFiles {
			if _, err := os.Stat(filepath.Join(root, folder, name)); err != nil {
				continue
			}
			if _, want := mcpProblems(root, folder, name, server); want != "" {
				out[filepath.ToSlash(filepath.Join(folder, name))] = want
			}
		}
	}
	return out
}

// valueOf returns the value that follows flagName in args, or "".
func valueOf(args []string, flagName string) string {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flagName {
			return args[i+1]
		}
	}
	return ""
}

func hasPair(args []string, flagName, value string) bool {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flagName && args[i+1] == value {
			return true
		}
	}
	return false
}

func loadJSON(path string) (map[string]any, error) {
	body, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("%s: %v", filepath.ToSlash(path), err)
	}
	var data map[string]any
	if err := json.Unmarshal(body, &data); err != nil {
		return nil, fmt.Errorf("%s: %v", filepath.ToSlash(path), err)
	}
	return data, nil
}

func distinct[V any](values map[string]V) int {
	var seen []string
	for _, v := range values {
		key := fmt.Sprint(v)
		if !slices.Contains(seen, key) {
			seen = append(seen, key)
		}
	}
	return len(seen)
}

// The release version follows Semantic Versioning and Conventional Commits:
//   - a type with "!" (for example "feat!: ...") or a BREAKING CHANGE footer raises the major;
//     before 1.0.0 it raises the minor instead, as SemVer allows any change in 0.x;
//   - feat raises the minor;
//   - fix and perf raise the patch;
//   - every other type (chore, docs, test, refactor, ci, build, style) makes no release.
//
// The version in plugin.json is the version of the kit: the MCP plugins ask for the servers of
// that version, so a release must carry the same number.

var header = regexp.MustCompile(`^([a-z]+)(?:\([^)]*\))?(!)?: (.+)$`)

const tagPattern = "v[0-9]*.[0-9]*.[0-9]*"

// Classify returns "major", "minor", "patch" or "" for one commit message.
func Classify(message string) string {
	lines := strings.Split(strings.TrimSpace(strings.ReplaceAll(message, "\r\n", "\n")), "\n")
	m := header.FindStringSubmatch(lines[0])
	if m == nil {
		return ""
	}
	if m[2] == "!" {
		return "major"
	}
	for _, l := range lines[1:] {
		if strings.HasPrefix(l, "BREAKING CHANGE:") || strings.HasPrefix(l, "BREAKING-CHANGE:") {
			return "major"
		}
	}
	switch m[1] {
	case "feat":
		return "minor"
	case "fix", "perf":
		return "patch"
	}
	return ""
}

func parseVersion(v string) ([3]int, bool) {
	var out [3]int
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

func bump(version, level string) string {
	p, _ := parseVersion(version)
	if level == "major" && p[0] == 0 {
		level = "minor"
	}
	switch level {
	case "major":
		return fmt.Sprintf("%d.0.0", p[0]+1)
	case "minor":
		return fmt.Sprintf("%d.%d.0", p[0], p[1]+1)
	}
	return fmt.Sprintf("%d.%d.%d", p[0], p[1], p[2]+1)
}

// NextVersion returns the version after last for these commit messages, or "" for no release.
func NextVersion(last string, messages []string) string {
	levels := map[string]bool{}
	for _, m := range messages {
		levels[Classify(m)] = true
	}
	for _, level := range []string{"major", "minor", "patch"} {
		if levels[level] {
			return bump(last, level)
		}
	}
	return ""
}

// Notes returns the release notes: the subject of each releasable commit, newest first.
func Notes(messages []string) string {
	var lines []string
	for _, m := range messages {
		if Classify(m) != "" {
			lines = append(lines, "- "+strings.SplitN(strings.TrimSpace(m), "\n", 2)[0])
		}
	}
	return strings.Join(lines, "\n") + "\n"
}

func git(args ...string) (string, error) {
	var out, errOut bytes.Buffer
	cmd := exec.Command("git", args...)
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		return "", errors.New(strings.TrimSpace(errOut.String()))
	}
	return out.String(), nil
}

func versionMain(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("version", flag.ContinueOnError)
	fs.SetOutput(stderr)
	next := fs.Bool("next", false, "print the version that the commits since the last tag call for, else nothing")
	notesFile := fs.String("notes", "", "with --next, write the release notes to this file")
	write := fs.String("write", "", "write this version into every plugin manifest")
	fs.Usage = func() {
		fmt.Fprint(stderr, `usage: go run ./scripts/check version [--next [--notes FILE] | --write VERSION]

The release workflow owns the version. With no flag it fails when plugin.json has another
version than the last tag, because no one raises it by hand; scripts/check.sh runs it. It also
accepts the next version when the release workflow's own commit wrote it and the release is not
published yet. --next
prints the version that the commits since the last tag call for, else nothing, and --notes writes
the release notes, one line per releasable commit. --write sets the version of every plugin
manifest; the release workflow commits it.
`)
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if *write != "" {
		if _, ok := parseVersion(*write); !ok {
			fmt.Fprintf(stderr, "not a version MAJOR.MINOR.PATCH: %q\n", *write)
			return 2
		}
		if err := writeVersion(".", *write); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		return 0
	}
	tag := ""
	if out, err := git("describe", "--tags", "--abbrev=0", "--match", tagPattern); err == nil {
		tag = strings.TrimSpace(out)
	}
	last, revisions := "0.0.0", "HEAD"
	if tag != "" {
		last, revisions = strings.TrimPrefix(tag, "v"), tag+"..HEAD"
	}
	log, err := git("log", "--format=%B%x00", revisions)
	if err != nil {
		fmt.Fprintf(stderr, "git log failed: %s\n", err)
		return 1
	}
	var messages []string
	for _, m := range strings.Split(log, "\x00") {
		if strings.TrimSpace(m) != "" {
			messages = append(messages, m)
		}
	}
	wanted := NextVersion(last, messages)
	if !*next {
		manifest, err := loadJSON("plugin.json")
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		have, _ := manifest["version"].(string)
		if tag != "" && have != last && !(have == wanted && releaseCommitWrote(have)) {
			fmt.Fprintf(stderr, "plugin.json has version %s, but the last release is %s; leave the version as the last tag, because the release workflow raises it\n", have, tag)
			return 1
		}
		// A plugin may expect the server of the release that its commits make, never a later one.
		ceiling := cmp.Or(wanted, have)
		code := 0
		for path, want := range expectedServers(".") {
			if _, ok := parseVersion(want); ok && contract.Older(ceiling, want) {
				fmt.Fprintf(stderr, "%s expects server %s, above the version %s that the commits release\n", path, want, ceiling)
				code = 1
			}
		}
		return code
	}
	if wanted == "" {
		return 0
	}
	if *notesFile != "" {
		if err := os.WriteFile(*notesFile, []byte(Notes(messages)), 0o644); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
	}
	fmt.Fprintln(stdout, wanted)
	return 0
}

// ReleaseSubject is the subject of the commit in which the release workflow writes a version.
func ReleaseSubject(version string) string { return "chore: release v" + version }

// releaseCommitWrote reports whether the last commit that changed plugin.json is the release
// workflow's commit of version, so a release that failed after its commit can be published.
func releaseCommitWrote(version string) bool {
	out, err := git("log", "-1", "--format=%s", "--", "plugin.json")
	return err == nil && strings.TrimSpace(out) == ReleaseSubject(version)
}

var versionField = regexp.MustCompile(`("version"\s*:\s*)"[^"]*"`)

// writeVersion sets the version field of every plugin manifest under root, keeping the rest of
// each file byte for byte.
func writeVersion(root, version string) error {
	for _, folder := range plugins {
		for _, m := range manifestFiles {
			path := filepath.Join(root, folder, m)
			body, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			loc := versionField.FindSubmatchIndex(body)
			if loc == nil {
				return fmt.Errorf("%s has no version field", filepath.ToSlash(path))
			}
			out := append(append(append([]byte{}, body[:loc[3]]...), '"'), version...)
			out = append(append(out, '"'), body[loc[1]:]...)
			if err := os.WriteFile(path, out, 0o644); err != nil {
				return err
			}
		}
	}
	return nil
}
