package fsops

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/is-equal/nudge/mcp/internal/contract"
)

// Ignore modes, reported in the "ignore" field of a search and a listing.
const (
	ignoreGit     = "git"     // the rules of git were applied
	ignoreDefault = "default" // git was not used; only .git and the excluded folders are skipped
)

const (
	// maxIgnoreBytes caps what git may print. Past it the rules are not used, because a cut list
	// would show ignored files as if they were not.
	maxIgnoreBytes = 16 << 20
	// maxNestedRepos bounds the git runs for repositories below the root (embedded repositories and
	// submodules) in one call.
	maxNestedRepos = 16
)

// ignores is what git says is ignored below a folder: whole folders (collapsed, without the
// trailing slash) and single files, as paths from the root with "/" separators.
type ignores struct {
	dirs    map[string]struct{}
	files   map[string]struct{}
	bin     string
	root    string // the root folder on disk
	seen    map[string]bool
	runs    int
	timeout time.Duration
	bad     []string // nested repositories whose rules were not applied
}

func (g *ignores) has(p string, dir bool) bool {
	if g == nil {
		return false
	}
	set := g.files
	if dir {
		set = g.dirs
	}
	_, ok := set[p]
	return ok
}

// A call of git is classified by what it means for the caller.
const (
	gitOK    = iota
	gitQuiet // not a work tree, or git is not here: the default rules, without a word
	gitFail  // git ran or was meant to and failed: the default rules, with a warning
	gitCut   // git printed more than the cap
	gitSlow  // git did not finish in its own time limit (a pipe named .gitignore blocks it)
	gitTree  // the work tree of git is not where the root is
)

// gitEnvAllow lists the only variables that git gets from the environment of the server. Anything
// else could change what git does: where it looks for its helpers (GIT_EXEC_PATH), what config it
// reads (GIT_CONFIG_PARAMETERS, GIT_CONFIG_COUNT and the KEY and VALUE pairs), which repository it
// uses (GIT_DIR and the like), what it prints to a log (GIT_TRACE*), or where discovery stops
// (GIT_CEILING_DIRECTORIES). The files of config that the person picked, GIT_CONFIG_GLOBAL and
// GIT_CONFIG_SYSTEM, stay, with GIT_CONFIG_NOSYSTEM, because they only name files.
var gitEnvAllow = map[string]bool{"PATH": true, "HOME": true, "USERPROFILE": true, "XDG_CONFIG_HOME": true, "APPDATA": true,
	"LOCALAPPDATA": true, "SYSTEMROOT": true, "SYSTEMDRIVE": true, "TMPDIR": true, "TEMP": true, "TMP": true, "USER": true,
	"LOGNAME": true, "GIT_CONFIG_GLOBAL": true, "GIT_CONFIG_SYSTEM": true, "GIT_CONFIG_NOSYSTEM": true}

// gitEnv builds the environment of git from an allowlist, then sets what makes it safe: no lock
// that a read does not need, no lazy fetch of a missing object (which would run the transport of
// the remote, and a remote URL can be a command), no protocol at all, and no prompt.
func gitEnv(env []string) []string {
	out := make([]string, 0, len(gitEnvAllow)+6)
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if gitEnvAllow[strings.ToUpper(name)] {
			out = append(out, kv)
		}
	}
	return append(out, "GIT_OPTIONAL_LOCKS=0", "GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=none", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
}

var (
	lazyFlagOnce sync.Once
	lazyFlag     bool
)

// hasNoLazyFetch is true when git knows --no-lazy-fetch, which came in 2.44. The variable
// GIT_NO_LAZY_FETCH does the same and is always set; the flag is the second line of defense.
func hasNoLazyFetch(bin string) bool {
	lazyFlagOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, bin, "--version")
		cmd.Env = gitEnv(os.Environ())
		configureProcess(cmd)
		cmd.WaitDelay = time.Second
		out, err := cmd.Output()
		if ctx.Err() != nil {
			reapGroup(cmd)
		}
		var major, minor int
		if err == nil {
			f := strings.Fields(string(out))
			if len(f) >= 3 {
				v := strings.SplitN(f[2], ".", 3)
				if len(v) >= 2 {
					major, _ = strconv.Atoi(v[0])
					minor, _ = strconv.Atoi(v[1])
				}
			}
		}
		lazyFlag = major > 2 || (major == 2 && minor >= 44)
	})
	return lazyFlag
}

// lsIgnored runs, in dir, the one git command that lists what is ignored.
//
// Git is run directly, never through a shell, with the environment of gitEnv, and with every
// config that can start a program or reach a remote switched off:
//   - core.fsmonitor is a command that git runs by itself;
//   - core.untrackedCache and the maintenance and gc settings are closed as well, so a read leaves
//     no trace and starts no background work;
//   - protocol.allow=never (and GIT_ALLOW_PROTOCOL=none) refuses every transport, so a remote URL
//     such as ext::sh -c ... or an ssh:// URL with core.sshCommand cannot run, even if something
//     made git try to fetch. Lazy fetch, which a partial clone does when the index points at a
//     missing blob, is also off (GIT_NO_LAZY_FETCH and --no-lazy-fetch);
//   - safe.bareRepository=explicit stops git from using a bare-looking folder that it finds by
//     discovery, which a planted layout could use.
//
// Hooks do not run for ls-files, and core.excludesFile and include.path only name files to read.
// The context ends git, with a process group that gets SIGTERM and then SIGKILL. Nothing in
// stderr reaches the response.
func lsIgnored(ctx context.Context, bin, dir, pathspec string, exact bool, timeout time.Duration) ([]byte, int) {
	// One budget for both commands, inside the budget of the call.
	bctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	top, status := runGit(bctx, bin, dir, "rev-parse", "--show-toplevel")
	if status == gitOK && !treeOK(dir, strings.TrimSpace(string(top)), exact) {
		return nil, gitTree
	}
	if status == gitOK {
		args := []string{"ls-files", "-z", "--others", "--ignored", "--exclude-standard", "--directory"}
		if pathspec != "" {
			args = append(args, "--", ":(literal)"+pathspec)
		}
		return runGitStatus(bctx, ctx, bin, dir, args...)
	}
	if ctx.Err() != nil {
		return nil, gitQuiet // the call reports its own timeout
	}
	if bctx.Err() != nil {
		return nil, gitSlow
	}
	return nil, status
}

func runGitStatus(bctx, ctx context.Context, bin, dir string, args ...string) ([]byte, int) {
	out, status := runGit(bctx, bin, dir, args...)
	switch {
	case status == gitOK:
	case ctx.Err() != nil:
		return nil, gitQuiet
	case bctx.Err() != nil:
		return nil, gitSlow
	}
	return out, status
}

// treeOK checks that the work tree of git is the folder or, unless exact, a folder above it. A
// core.worktree that points elsewhere would make git list another tree, whose paths would then be
// taken for paths of the root. The folder may be a sub-folder of its repository, so the ceiling of
// discovery is left alone.
func treeOK(dir, top string, exact bool) bool {
	real, err := filepath.EvalSymlinks(dir)
	if err != nil || top == "" {
		return false
	}
	top = filepath.Clean(filepath.FromSlash(top))
	if realTop, err := filepath.EvalSymlinks(top); err == nil {
		top = realTop
	}
	same := func(a, b string) bool { return a == b || (runtime.GOOS == "windows" && strings.EqualFold(a, b)) }
	if same(real, top) {
		return true
	}
	if exact {
		return false
	}
	rel, err := filepath.Rel(top, real)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// runGit runs one git command, hardened as lsIgnored says, and returns its output with a status.
func runGit(ctx context.Context, bin, dir string, cmdArgs ...string) ([]byte, int) {
	args := []string{}
	if hasNoLazyFetch(bin) {
		args = append(args, "--no-lazy-fetch")
	}
	args = append(args, "-c", "core.fsmonitor=false", "-c", "core.untrackedCache=false", "-c", "safe.bareRepository=explicit",
		"-c", "protocol.allow=never", "-c", "maintenance.auto=false", "-c", "gc.auto=0",
		"-c", "core.precomposeUnicode=false") // print the bytes as they are on disk, so they match the walk
	args = append(args, cmdArgs...)
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = dir
	cmd.Env = gitEnv(os.Environ())
	configureProcess(cmd)
	cmd.WaitDelay = 3 * time.Second
	stdout, stderr := &capWriter{max: maxIgnoreBytes}, &capWriter{max: 4 << 10}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	err := cmd.Run()
	switch {
	case ctx.Err() != nil:
		reapGroup(cmd)
		return nil, gitFail
	case err != nil && (bytes.Contains(stderr.buf, []byte("not a git repository")) || bytes.Contains(stderr.buf, []byte("work tree"))):
		return nil, gitQuiet
	case err != nil:
		return nil, gitFail
	case stdout.cut:
		return nil, gitCut
	}
	return stdout.buf, gitOK
}

// gitIgnores asks git, once, what is ignored below start. It returns nil with ignoreDefault when
// git is not on PATH, when the root is not in a work tree, or when git failed; the last case also
// returns a warning, because the agent would otherwise search ignored files without knowing.
func (f *server) gitIgnores(ctx context.Context, start loc) (*ignores, string, string) {
	if contract.LooksLikeGitDir(start.dir) {
		return nil, ignoreDefault, ""
	}
	bin, err := exec.LookPath("git")
	if err != nil {
		return nil, ignoreDefault, ""
	}
	spec := ""
	if !start.isRoot() {
		spec = start.fsPath()
	}
	raw, status := lsIgnored(ctx, bin, start.dir, spec, false, f.opts.GitTimeout)
	switch status {
	case gitQuiet:
		return nil, ignoreDefault, ""
	case gitFail:
		return nil, ignoreDefault, "git failed here, so its ignore rules were not applied; ignored files may appear"
	case gitSlow:
		return nil, ignoreDefault, "git did not finish in time (a pipe or a slow disk?), so its ignore rules were not applied; ignored files may appear"
	case gitTree:
		return nil, ignoreDefault, "the work tree of git is not this folder or a folder above it, so its ignore rules were not applied; ignored files may appear"
	case gitCut:
		return nil, ignoreDefault, "git printed too much, so its ignore rules were not applied; ignored files may appear"
	}
	g := &ignores{dirs: map[string]struct{}{}, files: map[string]struct{}{}, bin: bin, root: start.dir, seen: map[string]bool{}, timeout: f.opts.GitTimeout}
	if g.absorb(raw, "", start.fsPath()) {
		// The folder searched is itself ignored. Asking for it means searching it.
		return nil, ignoreDefault, ""
	}
	return g, ignoreGit, ""
}

// absorb adds the entries that git printed, below prefix. It reports whether one of them is the
// folder at startPath or a folder above it, or the folder git ran in (printed as "./").
func (g *ignores) absorb(raw []byte, prefix, startPath string) bool {
	for _, name := range bytes.Split(raw, []byte{0}) {
		if len(name) == 0 {
			continue
		}
		p := string(name)
		isDir := strings.HasSuffix(p, "/")
		p = path.Clean(p)
		if prefix != "" {
			p = path.Join(prefix, p)
		}
		if !isDir {
			g.files[p] = struct{}{}
			continue
		}
		if p == "." || (startPath != "." && (startPath == p || strings.HasPrefix(startPath, p+"/"))) {
			return true
		}
		g.dirs[p] = struct{}{}
	}
	return false
}

// enterPath looks, for the folder at p and each folder above it, for a repository below the root.
func (g *ignores) enterPath(ctx context.Context, root *os.Root, p string) {
	if g == nil || p == "." {
		return
	}
	parts := strings.Split(p, "/")
	for i := range parts {
		g.enter(ctx, root, strings.Join(parts[:i+1], "/"))
	}
}

// enter handles a folder that holds its own repository (an embedded one or a submodule): the
// rules of its .gitignore files are not in the answer of the repository above, which stops at the
// folder. The same hardened command runs in the folder, at most maxNestedRepos times in a call.
// Git runs only in a folder whose own .git is a file (a pointer) or a folder that is a git folder
// as git itself decides, and never in a folder that looks like a git folder itself.
func (g *ignores) enter(ctx context.Context, root *os.Root, p string) {
	if g == nil || g.seen[p] {
		return
	}
	g.seen[p] = true
	if st, err := root.Lstat(p); err != nil || !st.IsDir() {
		return
	}
	st, err := root.Lstat(p + "/.git")
	if err != nil {
		return
	}
	abs := filepath.Join(g.root, filepath.FromSlash(p))
	switch {
	case st.IsDir() && !contract.LooksLikeGitDir(filepath.Join(abs, ".git")):
		return
	case !st.IsDir() && !st.Mode().IsRegular():
		return
	case contract.LooksLikeGitDir(abs):
		return
	}
	if g.runs >= maxNestedRepos {
		g.bad = append(g.bad, p)
		return
	}
	g.runs++
	raw, status := lsIgnored(ctx, g.bin, abs, "", true, g.timeout)
	if status != gitOK {
		if ctx.Err() == nil {
			g.bad = append(g.bad, p)
		}
		return
	}
	g.absorb(raw, p, p)
}

// warning names the repositories below the root whose rules were not applied.
func (g *ignores) warning() []string {
	if g == nil || len(g.bad) == 0 {
		return nil
	}
	shown := g.bad[:min(3, len(g.bad))]
	return []string{fmt.Sprintf("git ignore rules were not applied in %d nested repositories (first: %s); ignored files may appear there", len(g.bad), strings.Join(shown, ", "))}
}

// capWriter keeps up to max bytes and drops the rest but reports success, so git never blocks on a
// full pipe.
type capWriter struct {
	max int
	buf []byte
	cut bool
}

func (w *capWriter) Write(p []byte) (int, error) {
	room := min(w.max-len(w.buf), len(p))
	if room > 0 {
		w.buf = append(w.buf, p[:room]...)
	}
	if room < len(p) {
		w.cut = true
	}
	return len(p), nil
}

// ignoreFor resolves the mode of a call: nil rules for include_ignored, which says nothing.
func (f *server) ignoreFor(ctx context.Context, start loc, include bool) (g *ignores, mode, warn string) {
	if include {
		return nil, "", ""
	}
	g, mode, warn = f.gitIgnores(ctx, start)
	g.enterPath(ctx, start.root, start.fsPath())
	return g, mode, warn
}
