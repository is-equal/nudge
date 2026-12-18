package doctor

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/is-equal/nudge/internal/skills/cli"
	"github.com/is-equal/nudge/internal/textdiff"
)

const syncUsage = `usage: nudge sync [--check | --apply] [PATH] [--kit DIR]

Compare a project's kit copies with the nudge kit, and write the kit versions on request.

PATH is the project root (default: the current folder); --kit DIR is the kit root (default:
$NUDGE_KIT). The kit copies are the kit blocks (<!-- nudge:begin <id> vN --> ...
<!-- nudge:end <id> -->) of the instruction file and the generic rules in the project's rules
folder. The instruction file is AGENTS.md when it has a nudge marker, else CLAUDE.md (the
Claude-only layout). A marker inside code does not count.

--check (the default) prints a unified diff of each copy that differs and writes nothing.
--apply writes the kit version of each kit block and each generic rule, and adds a missing
generic rule. It replaces only the bytes of each block and keeps the line ends of each file. It
never changes a project section or any other file. It reports and skips a missing kit block,
because its place in the file is the project's choice, and a file that is a link or lies outside
the project. It writes nothing when a kit block appears more than once.

Exit code: 0 when every copy equals the kit (after --apply: when everything was written), 1 when
something differs, is missing, is a duplicate or was skipped, 2 on a usage error, without a kit,
when the project has no nudge files, or when a file is not UTF-8.
`

// SyncMain runs `nudge sync`. It returns the exit code.
func SyncMain(version string, args []string, stdout, stderr io.Writer) int {
	cmd := cli.New("nudge sync", syncUsage)
	check := cmd.Bool("check", true, "")
	apply := cmd.Bool("apply", false, "")
	kitDir := kitFlag(cmd)
	pos, code, ok := cmd.Parse(args, stdout, stderr)
	switch {
	case !ok:
		return code
	case len(pos) > 1:
		return cmd.UsageError(stderr, "too many arguments")
	case *apply && *check && flagSet(cmd, "check"):
		return cmd.UsageError(stderr, "--check and --apply exclude each other")
	}
	path := "."
	if len(pos) == 1 {
		path = pos[0]
	}
	kit := openKit(stdout, version, *kitDir)
	if kit == "" {
		fmt.Fprintln(stdout, "kit not found: pass --kit with the folder of the kit (the plugin or a clone), or set NUDGE_KIT")
		return 2
	}
	root, _ := filepath.Abs(path)
	root = resolve(root)
	code, err := syncProject(stdout, root, kit, *apply)
	if err != nil {
		fmt.Fprintln(stdout, err)
		return 2
	}
	return code
}

func flagSet(cmd *cli.Command, name string) bool {
	set := false
	cmd.Visit(func(f *flag.Flag) { set = set || f.Name == name })
	return set
}

// readRaw returns a file with its own line ends. A file that is not UTF-8 is an error, because
// a replaced byte would be lost on write.
func readRaw(p string) (string, error) {
	data, err := os.ReadFile(p)
	if err == nil && !utf8.Valid(data) {
		err = fmt.Errorf("%s: not UTF-8; fix the encoding first", p)
	}
	return string(data), err
}

// lineEnd returns the line end of the first line of text.
func lineEnd(text string) string {
	if first, _, _ := strings.Cut(text, "\n"); strings.HasSuffix(first, "\r") {
		return "\r\n"
	}
	return "\n"
}

var errNoNudge = errors.New("no nudge files (neither AGENTS.md nor CLAUDE.md has nudge blocks); use the setup skill")

func syncProject(w io.Writer, root, kit string, apply bool) (int, error) {
	l, mine, err := findLayout(root, readRaw)
	if err != nil {
		return 2, err
	}
	if l == nil {
		return 2, fmt.Errorf("%s: %w", root, errNoNudge)
	}
	template, err := readRaw(filepath.Join(kit, "templates", "AGENTS.md"))
	if err != nil {
		return 2, err
	}
	copies, err := compareKit(mine, parseDoc(template), root, l.rules, kit, readRaw)
	if err != nil {
		return 2, err
	}
	name := l.instructions
	var changed []kitCopy
	dirty, duplicates := false, false
	for _, k := range copies {
		dirty = dirty || k.state != same
		if k.state == duplicate {
			duplicates = true
			fmt.Fprintf(w, "duplicate: %s kit block %s appears %d times; keep one by hand\n", name, k.name, k.count)
		}
	}
	switch {
	case !dirty:
		fmt.Fprintln(w, "nothing to update: the kit copies equal the kit")
		return 0, nil
	case duplicates && apply:
		fmt.Fprintln(w, "wrote nothing: keep one copy of each kit block, then run again")
		return 1, nil
	case !apply:
		for _, k := range copies {
			switch {
			case k.state == differs && !k.rule:
				fmt.Fprintf(w, "differs: %s kit block %s\n%s", name, k.name, textdiff.Diff(name, []byte(k.have), "kit/templates/AGENTS.md", []byte(k.want)))
			case k.state == missing && !k.rule:
				fmt.Fprintf(w, "missing: %s kit block %s; place it in the file by hand:\n%s", name, k.name, k.want)
			case k.state == differs:
				fmt.Fprintf(w, "differs: %s\n%s", k.name, textdiff.Diff(k.name, []byte(k.have), "kit/templates/rules/"+filepath.Base(k.name), []byte(k.want)))
			case k.state == missing:
				fmt.Fprintf(w, "missing: %s\n", k.name)
			}
		}
		return 1, nil
	}
	for _, k := range copies {
		if k.state == differs && !k.rule {
			changed = append(changed, k)
		}
	}
	skipped, err := writeCopies(w, root, name, mine.text, changed, copies)
	if err != nil {
		return 2, err
	}
	gaps := skipped > 0
	for _, k := range copies {
		if k.state == missing && !k.rule {
			gaps = true
			fmt.Fprintf(w, "missing: %s kit block %s; place it in the file by hand\n", name, k.name)
		}
	}
	if gaps {
		return 1, nil
	}
	return 0, nil
}

// outside reports a link, or a path that resolves outside the project, because a write there
// would reach another file.
func outside(root, p string) bool {
	return isLink(p) || !inside(resolve(p), root)
}

// writeCopies writes the changed blocks into the instruction file and each differing or missing
// rule, and returns the number of files skipped because they lie outside. Each block gets the kit
// text with the line end of the block, and each rule the line end of the old rule.
func writeCopies(w io.Writer, root, name, text string, changed, copies []kitCopy) (int, error) {
	skipped := 0
	path := filepath.Join(root, name)
	if len(changed) > 0 && outside(root, path) {
		fmt.Fprintf(w, "skipped: %s is a link or lies outside the project; update its kit blocks by hand\n", name)
		skipped++
	} else if len(changed) > 0 {
		out := text
		for i := len(changed) - 1; i >= 0; i-- {
			b := changed[i].mine
			old, kitText := text[b.start:b.end], changed[i].want
			if !strings.HasSuffix(old, "\n") {
				kitText = strings.TrimRight(kitText, "\n")
			}
			out = out[:b.start] + strings.ReplaceAll(kitText, "\n", lineEnd(old)) + out[b.end:]
		}
		if err := os.WriteFile(path, []byte(out), 0o666); err != nil {
			return skipped, err
		}
		for _, k := range changed {
			fmt.Fprintf(w, "updated: %s kit block %s\n", name, k.name)
		}
	}
	for _, k := range copies {
		if !k.rule || k.state == same {
			continue
		}
		mine := filepath.Join(root, filepath.FromSlash(k.name))
		if outside(root, mine) {
			fmt.Fprintf(w, "skipped: %s is a link or lies outside the project; update it by hand\n", k.name)
			skipped++
			continue
		}
		verb := "added"
		if k.state == differs {
			verb = "updated"
		}
		if err := os.MkdirAll(filepath.Dir(mine), 0o777); err != nil {
			return skipped, err
		}
		if err := os.WriteFile(mine, []byte(strings.ReplaceAll(k.want, "\n", k.lineEnd)), 0o666); err != nil {
			return skipped, err
		}
		fmt.Fprintf(w, "%s: %s\n", verb, k.name)
	}
	return skipped, nil
}
