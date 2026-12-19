package contract

import (
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// A server started without --root learns its roots from the client on the first tool call, and
// keeps them until it exits. A plugin cannot pass the project folder on every client: Claude Code
// gives it in CLAUDE_PROJECT_DIR, which its plugin passes as --root, Antigravity answers
// roots/list, and Codex sends the folder of its session in the metadata of each call. Both come
// from the client itself, not from the model, so they are configuration in the same sense as a
// flag.

// codexSandboxState is the metadata key under which Codex sends its sandbox state, including the
// folder of the session, to a server that advertises the capability of the same name.
const codexSandboxState = "codex/sandbox-state"

// rootsInput is the id of the input request that asks the client for its roots. The SDK sends it
// as roots/list on an older protocol, and the client answers it and retries the call on the
// 2026-07-28 protocol, which forbids a request from the server in the middle of a call.
const rootsInput = "nudge_roots"

// clientLimits holds the default size limit of one response for the clients whose own limit is
// lower than the server default. Each sits below the client's limit, so the server cuts a page
// with a clear message before the client cuts the text without one. Measured on 2026-12-18:
// Codex 0.179 keeps about 10,000 tokens of a tool result and truncates the middle of the rest;
// the Antigravity CLI 1.6 keeps 10 KB inline and saves a larger result to a file.
var clientLimits = map[string]int{
	"codex-mcp-client":   24 * 1024,
	"antigravity-client": 8 * 1024,
}

// OnRoots registers a function that sets up a tool package for the roots, such as opening them.
// With roots from --root it runs at once; else it runs when the first call binds them. An error
// fails that call and leaves the roots unbound, so the next call tries again.
func (s *Server) OnRoots(fn func(*Roots) error) error {
	s.bindMu.Lock()
	defer s.bindMu.Unlock()
	if s.Roots != nil {
		return fn(s.Roots)
	}
	s.onBind = append(s.onBind, fn)
	return nil
}

// askRoots returns a result that asks the client for its roots, when the server has none yet, the
// call has no other source and the client offers roots; else nil.
func (s *Server) askRoots(req *mcp.CallToolRequest) *mcp.CallToolResult {
	s.bindMu.Lock()
	defer s.bindMu.Unlock()
	if s.Roots != nil || req.Params == nil || req.Params.InputResponses[rootsInput] != nil || !offersRoots(req) {
		return nil
	}
	if _, ok := codexSessionDir(req); ok {
		return nil
	}
	return &mcp.CallToolResult{InputRequests: mcp.InputRequestMap{rootsInput: &mcp.ListRootsParams{}}}
}

func offersRoots(req *mcp.CallToolRequest) bool {
	if req.Session == nil {
		return false
	}
	p := req.Session.InitializeParams()
	return p != nil && p.Capabilities != nil && p.Capabilities.RootsV2 != nil
}

// bind makes sure the server has its roots before a tool runs.
func (s *Server) bind(req *mcp.CallToolRequest) *Error {
	s.bindMu.Lock()
	defer s.bindMu.Unlock()
	if s.Roots != nil {
		if s.discovered {
			return s.checkSession(req)
		}
		return nil
	}
	dirs, source, e := discoverRoots(req)
	if e != nil {
		return e
	}
	for _, d := range dirs {
		if e := refuseBroad(d); e != nil {
			return e
		}
	}
	roots, err := NewRoots(dirs)
	if err != nil {
		return asError(err)
	}
	if err := roots.checkOutside(s.Cfg.StateDir); err != nil {
		return asError(err)
	}
	roots.AddTemp(s.Cfg.TempDirs, s.Cfg.StateDir)
	for _, fn := range s.onBind {
		if err := fn(roots); err != nil {
			s.log.Error("bind", "error", err.Error())
			return Errorf(InternalError, "the server could not open the project folder; the details are in its log")
		}
	}
	s.Roots, s.discovered, s.onBind = roots, true, nil
	s.log.Info("roots", "source", source, "roots", roots.Dirs())
	return nil
}

// checkSession fails a Codex call whose session folder is outside the roots that an earlier call
// bound, because the call is about another project.
func (s *Server) checkSession(req *mcp.CallToolRequest) *Error {
	dir, ok := codexSessionDir(req)
	if !ok {
		return nil
	}
	if _, _, e := s.Roots.Resolve(dir); e != nil {
		return Errorf(InvalidState, "this server serves %s, but the call comes from a session in %s; start a new session for that project", strings.Join(s.Roots.Dirs(), ", "), dir)
	}
	return nil
}

// discoverRoots takes the roots that the client answered, else the folder of a Codex session.
func discoverRoots(req *mcp.CallToolRequest) ([]string, string, *Error) {
	if req.Params != nil {
		if res, ok := req.Params.InputResponses[rootsInput].(*mcp.ListRootsResult); ok {
			var dirs []string
			for _, r := range res.Roots {
				if d, ok := fileURIPath(r.URI); ok {
					dirs = append(dirs, d)
				}
			}
			if len(dirs) > 0 {
				return dirs, "roots/list", nil
			}
		}
	}
	if dir, ok := codexSessionDir(req); ok {
		return []string{dir}, "codex session", nil
	}
	return nil, "", noRoot()
}

func noRoot() *Error {
	e := Errorf(InvalidState, "the server has no project folder: the client gave none; start it with --root DIR")
	e.UserAction = true
	return e
}

// codexSessionDir reads the folder of the session from the metadata that Codex sends.
func codexSessionDir(req *mcp.CallToolRequest) (string, bool) {
	if req.Params == nil {
		return "", false
	}
	state, _ := req.Params.Meta[codexSandboxState].(map[string]any)
	uri, _ := state["sandboxCwd"].(string)
	return fileURIPath(uri)
}

// fileURIPath turns a file URI into a local path. Any other scheme is not a folder.
func fileURIPath(uri string) (string, bool) {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" || (u.Host != "" && u.Host != "localhost") || u.Path == "" {
		return "", false
	}
	p := u.Path
	if runtime.GOOS == "windows" {
		// file:///C:/work gives /C:/work.
		p = strings.TrimPrefix(p, "/")
	}
	return filepath.FromSlash(p), true
}

// refuseBroad refuses a filesystem root, the home folder or a folder that holds it as a
// discovered root, because a client started outside a project would otherwise hand the agent
// every file of the person.
func refuseBroad(dir string) *Error {
	clean := filepath.Clean(dir)
	broad := filepath.Dir(clean) == clean
	if home, err := os.UserHomeDir(); err == nil && holds(clean, home) {
		broad = true
	}
	if !broad {
		return nil
	}
	e := Errorf(InvalidState, "the client gave %s as the project folder, which is too broad; open the project folder itself, or start the server with --root DIR", clean)
	e.UserAction = true
	return e
}

// holds reports whether dir is target or one of its parents, after symlinks.
func holds(dir, target string) bool {
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	if real, err := filepath.EvalSymlinks(target); err == nil {
		target = real
	}
	_, in := inside(dir, target)
	return in
}

// asError keeps an *Error as it is and wraps any other error.
func asError(err error) *Error {
	if e, ok := err.(*Error); ok {
		return e
	}
	return Errorf(InvalidPath, "%v", err)
}

// MaxResponseBytes is the size limit of one response: --max-response-bytes, or without it the
// limit of the client, set once when the client initializes.
func (s *Server) MaxResponseBytes() int {
	return int(s.limit.Load())
}

// chooseLimit sets the limit of the client once, from the name it gave when it connected. One
// process serves one client over stdio.
func (s *Server) chooseLimit(session *mcp.ServerSession) {
	s.limitOnce.Do(func() {
		if s.Cfg.LimitSet || session == nil {
			return
		}
		p := session.InitializeParams()
		if p == nil || p.ClientInfo == nil {
			return
		}
		if n, known := clientLimits[p.ClientInfo.Name]; known && n < s.Cfg.MaxResponseBytes {
			s.limit.Store(int64(n))
			s.log.Info("limit", "client", p.ClientInfo.Name, "max_response_bytes", n)
		}
	})
}
