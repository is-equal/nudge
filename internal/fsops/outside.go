package fsops

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/is-equal/nudge/internal/contract"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// A path outside the project and the temp folders is reached only when the person allows it. The
// server asks through the client (elicitation) and takes as consent only an accept whose content
// has allow: true. The person allows it once, for this call, or for its folder until the server
// stops, for reading or for changing apart. A path that can hold credentials or the settings of an
// agent tool is asked for each call and never covered by a folder. The server's own state
// folder, with the backups, is never reached, so a restore keeps working.

// access is what one call may reach outside the project: write is true for a tool that changes
// files.
type access struct {
	c     *contract.Call
	write bool
}

func reading(c *contract.Call) *access { return &access{c: c} }
func writing(c *contract.Call) *access { return &access{c: c, write: true} }

// grant is a folder that the person allowed for the rest of the session.
type grant struct {
	dir   string
	write bool
}

// outsideState holds the folders allowed for the session and the roots opened outside the project.
type outsideState struct {
	mu     sync.Mutex
	grants []grant
	roots  map[string]*os.Root
	// state is the server's state folder with its symlinks resolved, found once.
	stateOnce sync.Once
	state     string
}

func (o *outsideState) granted(real string, write bool) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.ContainsFunc(o.grants, func(g grant) bool {
		_, in := belowDir(g.dir, real)
		return in && (g.write || !write)
	})
}

func (o *outsideState) allow(dir string, write bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.grants = append(o.grants, grant{dir: dir, write: write})
}

// root opens dir once and keeps it for the session.
func (o *outsideState) root(dir string) (*os.Root, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if r, ok := o.roots[dir]; ok {
		return r, nil
	}
	r, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	if o.roots == nil {
		o.roots = map[string]*os.Root{}
	}
	o.roots[dir] = r
	return r, nil
}

func (o *outsideState) has(dir string) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	_, ok := o.roots[dir]
	return ok
}

// belowDir reports whether target is base or below it, comparing whole path elements, and gives the
// path from base.
func belowDir(base, target string) (string, bool) {
	rel, err := filepath.Rel(base, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return rel, true
}

// Paths below the home folder that can hold credentials (the list of the setup skill's
// secret-files.md), the settings and hooks of agent tools, or a shell's start files, which run
// commands. A name ending in / is a folder.
var sensitiveHome = []string{
	".ssh/", ".gnupg/", ".aws/", ".config/gcloud/", ".azure/", ".kube/", ".docker/config.json",
	".npmrc", ".pypirc", ".netrc", ".git-credentials", ".config/git/credentials",
	".m2/settings.xml", ".m2/settings-security.xml", ".gradle/gradle.properties", ".android/debug.keystore",
	".claude/settings*.json", ".claude.json", ".codex/", ".gemini/",
	".zshrc", ".zshenv", ".zprofile", ".zlogin", ".zlogout",
	".bashrc", ".bash_profile", ".bash_login", ".bash_logout", ".profile", ".config/fish/",
}

// sensitiveName are file names that configure an agent tool wherever they are.
var sensitiveName = []string{".mcp.json"}

// sensitive reports whether the absolute path p can hold credentials or settings that the person
// must allow by name.
func sensitive(p string) bool { return sensitiveIn(realHome(), p) }

// realHome is the home folder with its symlinks resolved, found once: a walk asks for every entry.
var realHome = sync.OnceValue(func() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	if real, err := filepath.EvalSymlinks(home); err == nil {
		return real
	}
	return home
})

// sensitiveIn is sensitive for the home folder home ("" for none).
func sensitiveIn(home, p string) bool {
	if slices.Contains(sensitiveName, filepath.Base(p)) {
		return true
	}
	if home == "" {
		return false
	}
	rel, ok := belowDir(home, p)
	if !ok || rel == "." {
		return false
	}
	rel = filepath.ToSlash(rel)
	for _, s := range sensitiveHome {
		if dir, isDir := strings.CutSuffix(s, "/"); isDir {
			if rel == dir || strings.HasPrefix(rel, dir+"/") {
				return true
			}
			continue
		}
		if ok, _ := path.Match(s, rel); ok {
			return true
		}
	}
	return false
}

// hidden reports whether a walk outside the project leaves the absolute path p out: a sensitive
// path, the server's state folder, or a root, whose own rules apply only through the root.
func (f *server) hidden(p string) bool {
	if sensitive(p) || f.inState(p) {
		return true
	}
	return slices.ContainsFunc(f.s.Roots.All(), func(dir string) bool {
		_, in := belowDir(dir, p)
		return in
	})
}

func (f *server) inState(p string) bool {
	if f.s.Cfg.StateDir == "" {
		return false
	}
	f.out.stateOnce.Do(func() {
		f.out.state = f.s.Cfg.StateDir
		if real, err := filepath.EvalSymlinks(f.out.state); err == nil {
			f.out.state = real
		}
	})
	_, in := belowDir(f.out.state, p)
	return in || belowState(f.s.Cfg.StateDir, p)
}

func belowState(state, p string) bool {
	_, in := belowDir(filepath.Clean(state), p)
	return in
}

// isOutside reports whether dir is a root that the server opened outside the project.
func (f *server) isOutside(dir string) bool { return f.out.has(dir) }

// rootOf returns the opened root of dir, inside or outside the project.
func (f *server) rootOf(dir string) *os.Root {
	if r, ok := f.roots[dir]; ok {
		return r
	}
	r, _ := f.out.root(dir)
	return r
}

// outside resolves an absolute path that is outside every root. It answers with the root of the
// project when the path leads there through a symlink. Else it needs the person's consent: a folder
// allowed for the session, an answer to a question of an earlier round, or a question now. at, when
// set, is the folder the location must keep, as a backup recorded it.
func (f *server) outside(ac *access, p, at string, refused *contract.Error) (loc, *contract.Error) {
	abs := filepath.Clean(p)
	if !filepath.IsAbs(abs) || ac == nil {
		refused.Message += outsideHint
		return loc{}, refused
	}
	dir, missing := nearestReal(filepath.Dir(abs))
	real := filepath.Join(dir, missing, filepath.Base(abs))
	if real != abs {
		if d, rel, e := f.s.Roots.Resolve(real); e == nil {
			if rel == "" {
				rel = "."
			}
			return loc{root: f.roots[d], dir: d, rel: rel}, nil
		}
	}
	if f.inState(real) || f.inState(abs) {
		return loc{}, contract.Errorf(contract.PathNotAllowed, "the path is in the folder where the server keeps its backups, which the tools never reach").On(abs)
	}
	if hasGitComponent(real) {
		if ac.write {
			return loc{}, gitRefusal(abs)
		}
		return loc{}, readRefusal(abs)
	}
	base := dir
	if at != "" {
		base = filepath.Clean(at)
	}
	rel, ok := belowDir(base, real)
	if !ok {
		return loc{}, refused
	}
	if rel == "." {
		base, rel = filepath.Dir(base), filepath.Base(base)
	}
	byName := sensitive(real) || sensitive(abs)
	approved := !byName && f.out.granted(real, ac.write)
	if !approved {
		key := questionKey(ac.write, real)
		answer, asked := ac.c.Answer(key)
		switch {
		case asked && consented(answer):
			approved = true
			if !byName && answer.Content["scope"] == "folder" {
				f.out.allow(grantDir(real), ac.write)
			}
		case asked:
			return loc{}, contract.Errorf(contract.PathNotAllowed, "the person did not allow %s this path outside the project; do not reach it another way, and ask the person if the task needs it", verb(ac.write)).On(abs)
		case ac.c.CanAsk():
			ac.c.Ask(key, question(ac.write, real, byName))
			return loc{}, contract.Errorf(contract.PathNotAllowed, "the path is outside the project, so the server asks the person").On(abs)
		default:
			refused.Message += outsideHint
			return loc{}, refused
		}
	}
	r, err := f.out.root(base)
	if err != nil {
		return loc{}, fsError(err, abs)
	}
	return loc{root: r, dir: base, rel: rel, approved: byName}, nil
}

// consented is true only for an accept whose content says allow: true. A decline, a cancel, an
// empty or broken answer, or an error is no consent.
func consented(r *mcp.ElicitResult) bool {
	if r == nil || r.Action != "accept" {
		return false
	}
	allow, ok := r.Content["allow"].(bool)
	return ok && allow
}

// grantDir is the folder that a session grant for real covers: real itself when it is a folder,
// else its parent.
func grantDir(real string) string {
	if st, err := os.Stat(real); err == nil && st.IsDir() {
		return real
	}
	return filepath.Dir(real)
}

func verb(write bool) string {
	if write {
		return "changing"
	}
	return "reading"
}

// questionKey names the question for one path and one kind of access, so the answer of an earlier
// round finds its path again.
func questionKey(write bool, real string) string {
	sum := sha256.Sum256([]byte(real))
	kind := "read"
	if write {
		kind = "write"
	}
	return "nudge_fs_" + kind + "_" + hex.EncodeToString(sum[:])[:16]
}

// question is the form that the client shows to the person. It names the action and the exact path.
func question(write bool, real string, byName bool) *mcp.ElicitParams {
	action := "read"
	if write {
		action = "change"
	}
	props := map[string]any{
		"allow": map[string]any{"type": "boolean", "title": "Allow", "default": false},
	}
	msg := fmt.Sprintf("filesystem-mcp: the agent asks to %s %s, outside the project.", action, real)
	if byName {
		msg += " The path can hold credentials or the settings of an agent tool, so it is allowed for this call only."
	} else {
		props["scope"] = map[string]any{
			"type": "string", "title": "For", "enum": []string{"once", "folder"}, "default": "once",
			"description": fmt.Sprintf("once: this call only; folder: also later calls that %s files below %s, until the agent tool restarts", action, grantDir(real)),
		}
	}
	return &mcp.ElicitParams{Mode: "form", Message: msg, RequestedSchema: map[string]any{
		"type": "object", "properties": props, "required": []string{"allow"},
	}}
}

// nearestReal resolves the symlinks of the longest existing prefix of the absolute path p and
// returns it with the rest, which does not exist yet.
func nearestReal(p string) (dir, missing string) {
	for d := p; ; d = filepath.Dir(d) {
		if real, err := filepath.EvalSymlinks(d); err == nil {
			if st, err := os.Stat(real); err == nil && st.IsDir() {
				rest, _ := filepath.Rel(d, p)
				if rest == "." {
					rest = ""
				}
				return real, rest
			}
		}
		if filepath.Dir(d) == d {
			return d, strings.TrimPrefix(p, d)
		}
	}
}
