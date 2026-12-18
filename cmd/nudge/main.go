// Command nudge runs the deterministic checks of the nudge skills: the doctor of the agent files,
// the sync of the kit copies and the checks of the explain skill. The skills call it with the
// folder of the kit (--kit), because the kit content comes from the plugin and the binary holds
// only the logic.
package main

import (
	"fmt"
	"io"
	"os"

	"github.com/is-equal/nudge/internal/contract"
	"github.com/is-equal/nudge/internal/skills/doctor"
	"github.com/is-equal/nudge/internal/skills/explain"
)

var version = "dev"

const usage = `usage: nudge COMMAND [ARGS]

Commands:
  doctor [ai] [PATH] [--changed] [--kit DIR]   check the agent files of a project
  sync [--check | --apply] [PATH] [--kit DIR]  bring the kit copies of a project up to the kit
  explain check-links | check-svg | check-split | docs-folder [ARGS]
                                               the checks of the explain skill
  version                                      print the version

Each command prints its own usage with --help.
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	switch args[0] {
	case "doctor":
		return doctor.Main(version, args[1:], stdout, stderr)
	case "sync":
		return doctor.SyncMain(version, args[1:], stdout, stderr)
	case "explain":
		return explain.Main(args[1:], stdout, stderr)
	case "version", "--version":
		fmt.Fprintln(stdout, contract.VersionLine("nudge", version))
		return 0
	case "-h", "--help", "help":
		fmt.Fprint(stdout, usage)
		return 0
	}
	fmt.Fprintf(stderr, "nudge: unknown command %q\n\n%s", args[0], usage)
	return 2
}
