package gitops

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/is-equal/nudge/internal/contract"
)

// spec describes one git command. paths go after "--" and are literal, never globs or magic.
type spec struct {
	args     []string
	paths    []string
	stdin    string
	readOnly bool
	// cutOK lets the caller handle output that was cut at the cap, such as a patch.
	cutOK bool
	// config adds key=value pairs as command-line config, which wins over every config file.
	config [][2]string
	// extraEnv adds environment variables for this command only.
	extraEnv []string
	// excludes leaves these paths out, each literal, after paths.
	excludes []string
	// filePaths passes paths as plain file names, for a command such as blame that takes a file and
	// not a pathspec.
	filePaths bool
	// stdout, when set, receives the output as a stream and nothing is capped or kept.
	stdout io.Writer
	// lock, when set, records the pid of git while it runs, see repoLock.track.
	lock *repoLock
}

type output struct {
	stdout    string
	stderr    string
	code      int
	truncated bool
}

func (o output) failed() bool { return o.code != 0 }

type capBuffer struct {
	max       int
	buf       []byte
	truncated bool
}

// Write drops what is over the limit but reports success, so git never blocks on a full pipe.
func (b *capBuffer) Write(p []byte) (int, error) {
	room := b.max - len(b.buf)
	if room > len(p) {
		room = len(p)
	}
	if room > 0 {
		b.buf = append(b.buf, p[:room]...)
	}
	if room < len(p) {
		b.truncated = true
	}
	return len(p), nil
}

// literalPathspec makes one path match only itself: no glob, no magic, and a leading dash is safe
// because it goes after "--".
func literalPathspec(p string) string { return ":(literal)" + p }

// try runs git and returns the output of a failed command too. The error is set only when git
// could not run or the call was cancelled.
func (s *service) try(ctx context.Context, dir string, sp spec) (output, *contract.Error) {
	args := sp.args
	if len(sp.paths) > 0 || len(sp.excludes) > 0 {
		// Each path is literal on its own, with :(literal). The global --literal-pathspecs would
		// put GIT_LITERAL_PATHSPECS=1 in the environment of the hooks, which would then run
		// differently than in the person's terminal.
		args = append(append([]string{}, args...), "--")
		for _, p := range sp.paths {
			if sp.filePaths {
				args = append(args, p)
			} else {
				args = append(args, literalPathspec(p))
			}
		}
		for _, p := range sp.excludes {
			args = append(args, ":(exclude,literal)"+p)
		}
	}
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = gitEnvironment(os.Environ(), sp)
	if sp.stdin != "" {
		cmd.Stdin = strings.NewReader(sp.stdin)
	}
	configureProcess(cmd)
	cmd.WaitDelay = 3 * time.Second
	stdout := &capBuffer{max: 4 * s.srv.MaxResponseBytes()}
	stderr := &capBuffer{max: 64 << 10}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	if sp.stdout != nil {
		cmd.Stdout = sp.stdout
	}

	err := cmd.Start()
	if err == nil {
		if sp.lock != nil {
			// The record is cleared after reapGroup too, which waits for a cancelled git's group.
			sp.lock.track(cmd.Process.Pid)
			defer sp.lock.track(0)
		}
		err = cmd.Wait()
	}
	out := output{stdout: string(stdout.buf), stderr: string(stderr.buf), truncated: stdout.truncated}
	if ctx.Err() != nil {
		reapGroup(cmd)
		return out, contract.Errorf(contract.GitCommandFailed, "git was interrupted")
	}
	var exit *exec.ExitError
	switch {
	case err == nil:
		return out, nil
	case errors.As(err, &exit):
		out.code = exit.ExitCode()
		return out, nil
	case errors.Is(err, exec.ErrNotFound):
		return out, contract.Errorf(contract.GitCommandFailed, "the git executable was not found in PATH")
	}
	return out, contract.Errorf(contract.GitCommandFailed, "git could not start: %s", redact(err.Error()))
}

// gitEnv adds only what the server needs. The person's own environment stays as it is.
func gitEnv(sp spec) []string {
	// The editors are set for every command, so none can open the person's editor and hang.
	// Messages always come through -m or -F.
	env := []string{"GIT_TERMINAL_PROMPT=0", "LC_ALL=C", "GIT_EDITOR=true", "GIT_SEQUENCE_EDITOR=true"}
	if sp.readOnly {
		env = append(env, "GIT_OPTIONAL_LOCKS=0")
	}
	return env
}

// gitEnvironment builds the environment of one git command. safe.bareRepository=explicit stops
// git from using a bare-looking directory found by discovery, which a planted layout could use to
// run code. The pairs are appended to GIT_CONFIG_COUNT, so the person's own ones stay.
func gitEnvironment(base []string, sp spec) []string {
	count := 0
	for _, kv := range base {
		if v, ok := strings.CutPrefix(kv, "GIT_CONFIG_COUNT="); ok {
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				count = n
			}
		}
	}
	pairs := append([][2]string{{"safe.bareRepository", "explicit"}}, sp.config...)
	if !sp.readOnly {
		// Auto maintenance that a write command starts runs in the foreground, inside the
		// repository lock, so it never repacks while the next git-mcp write runs. It still runs
		// as the person configured it.
		pairs = append(pairs, [2]string{"gc.autoDetach", "false"}, [2]string{"maintenance.autoDetach", "false"})
	}
	env := append([]string{}, base...)
	for _, p := range pairs {
		env = append(env, "GIT_CONFIG_KEY_"+strconv.Itoa(count)+"="+p[0], "GIT_CONFIG_VALUE_"+strconv.Itoa(count)+"="+p[1])
		count++
	}
	env = append(env, "GIT_CONFIG_COUNT="+strconv.Itoa(count))
	env = append(env, gitEnv(sp)...)
	return append(env, sp.extraEnv...)
}

func (r *repo) try(ctx context.Context, sp spec) (output, *contract.Error) {
	sp.extraEnv = append(append([]string{}, sp.extraEnv...), r.env...)
	sp.lock = r.lock
	return r.s.try(ctx, r.top, sp)
}

// run runs git and turns a failed command into a classified error.
func (r *repo) run(ctx context.Context, sp spec) (output, *contract.Error) {
	out, err := r.try(ctx, sp)
	if err != nil {
		return out, err
	}
	if out.failed() {
		return out, r.fail(ctx, out)
	}
	if out.truncated && !sp.cutOK {
		return out, contract.Errorf(contract.LimitExceeded, "git printed more than the %d-byte limit, so the answer would be incomplete; narrow the request, for example with paths or a lower limit", 4*r.s.srv.MaxResponseBytes())
	}
	return out, nil
}

// readAll runs a read-only command whose output the server uses and never returns, so it is not
// cut at the response limit: a list that were cut would be used as if it were complete.
func (r *repo) readAll(ctx context.Context, sp spec) (string, *contract.Error) {
	var buf bytes.Buffer
	sp.stdout, sp.readOnly = &buf, true
	out, err := r.try(ctx, sp)
	if err != nil {
		return "", err
	}
	if out.failed() {
		return "", r.fail(ctx, out)
	}
	return buf.String(), nil
}

// read runs a read-only command.
func (r *repo) read(ctx context.Context, args ...string) (output, *contract.Error) {
	return r.run(ctx, spec{args: args, readOnly: true})
}

func (r *repo) readPaths(ctx context.Context, paths []string, args ...string) (output, *contract.Error) {
	return r.run(ctx, spec{args: args, paths: paths, readOnly: true})
}
