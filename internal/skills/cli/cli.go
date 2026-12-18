// Package cli parses the command line of the nudge subcommands: flags may stand before, between
// or after the positional arguments, --help prints the usage, and a usage error exits with 2.
package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
)

// Command is the flag set of one subcommand, with its usage text.
type Command struct {
	*flag.FlagSet
	usage string
}

// New returns the command name, such as "nudge explain check-links", with its usage text.
func New(name, usage string) *Command {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return &Command{fs, usage}
}

// Parse parses the flags and returns the positional arguments. ok is false after --help or a
// usage error, and code is then the exit code.
func (c *Command) Parse(args []string, stdout, stderr io.Writer) (pos []string, code int, ok bool) {
	for {
		if err := c.FlagSet.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				fmt.Fprint(stdout, c.usage)
				return nil, 0, false
			}
			return nil, c.UsageError(stderr, err.Error()), false
		}
		if c.NArg() == 0 {
			return pos, 0, true
		}
		pos, args = append(pos, c.Arg(0)), c.Args()[1:]
	}
}

// UsageError prints msg and the usage, and returns the exit code 2.
func (c *Command) UsageError(stderr io.Writer, msg string) int {
	fmt.Fprintf(stderr, "%s: %s\n\n%s", c.Name(), msg, c.usage)
	return 2
}

// List is a flag that can be given more than once and takes comma-separated values.
type List []string

func (l *List) String() string { return strings.Join(*l, ",") }

func (l *List) Set(v string) error {
	*l = append(*l, strings.Split(v, ",")...)
	return nil
}
