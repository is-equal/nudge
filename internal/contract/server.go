package contract

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Config is the static policy of a server. It comes from flags set by the person or the plugin,
// never from a tool call.
type Config struct {
	Name    string
	Version string
	// Origin is where the binary came from (OriginRelease, OriginGoInstall or OriginDev).
	Origin string
	Roots  []string
	// Profile "read" registers only read-only tools. "write" registers all tools.
	Profile string
	// AllowDestructive lets tools overwrite history, force a push or delete without a backup.
	AllowDestructive bool
	// Timeout bounds one tool call. A tool may set its own, longer timeout.
	Timeout time.Duration
	// MaxResponseBytes bounds the JSON of one response. Tools keep their own budgets below it.
	MaxResponseBytes int
	// LimitSet is true when the person gave MaxResponseBytes; else a client with a lower limit
	// of its own lowers it (clientLimits).
	LimitSet bool
	// ExpectVersion is the version that the plugin was released with. When the server is older,
	// its first response warns the agent, because the person installs and updates the binary.
	ExpectVersion string
	// StateDir keeps the server's own files, such as backups, outside the roots.
	StateDir string
	// TempDirs are the system temp folders that the tools also reach by absolute path (Roots.AddTemp).
	TempDirs []string
}

// ParseFlags reads the common flags. extra adds the flags of one server.
func ParseFlags(name, version string, args []string, extra func(*flag.FlagSet)) (Config, error) {
	v, origin := Describe(version)
	cfg := Config{Name: name, Version: v, Origin: origin}
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.Func("root", "allowed directory; repeat for several roots; without it the server asks the client for the project folder on the first call", func(v string) error {
		cfg.Roots = append(cfg.Roots, v)
		return nil
	})
	fs.StringVar(&cfg.Profile, "profile", "write", "tool profile: read or write")
	fs.BoolVar(&cfg.AllowDestructive, "allow-destructive", false, "allow history rewrites, forced pushes and deletions without backup")
	fs.DurationVar(&cfg.Timeout, "timeout", 60*time.Second, "time limit of one tool call")
	fs.IntVar(&cfg.MaxResponseBytes, "max-response-bytes", 48*1024, "size limit of one response")
	fs.StringVar(&cfg.StateDir, "state-dir", defaultStateDir(name), "directory for the server's own files, outside the roots")
	fs.StringVar(&cfg.ExpectVersion, "expect-version", "", "the version the plugin expects; an older server warns on its first response")
	showVersion := fs.Bool("version", false, "print the version and exit")
	if extra != nil {
		extra(fs)
	}
	if err := fs.Parse(args); err != nil {
		return cfg, err
	}
	fs.Visit(func(f *flag.Flag) { cfg.LimitSet = cfg.LimitSet || f.Name == "max-response-bytes" })
	if *showVersion {
		fmt.Fprintln(os.Stderr, VersionLine(name, version))
		os.Exit(0)
	}
	if cfg.Profile != "read" && cfg.Profile != "write" {
		return cfg, fmt.Errorf("--profile must be read or write")
	}
	if cfg.MaxResponseBytes < 4096 {
		return cfg, fmt.Errorf("--max-response-bytes must be at least 4096")
	}
	return cfg, nil
}

func defaultStateDir(name string) string {
	dir, err := os.UserCacheDir()
	if err != nil {
		// The temporary folder is shared, so the fallback is per user.
		return filepath.Join(os.TempDir(), fmt.Sprintf("nudge-%d", os.Getuid()), name)
	}
	return filepath.Join(dir, "nudge", name)
}

// Server wraps the SDK server with the shared policy and the audit log.
type Server struct {
	MCP *mcp.Server
	Cfg Config
	// Roots stays nil until the first call binds it, when the server started without --root.
	Roots     *Roots
	log       *slog.Logger
	tools     map[string]Tool
	limit     atomic.Int64
	limitOnce sync.Once
	warned    atomic.Bool
	// bindMu guards Roots, discovered and onBind while the roots are bound.
	bindMu     sync.Mutex
	discovered bool
	onBind     []func(*Roots) error
}

// NewServer builds a server. instructions tell any model how to use the tools; keep them short.
// The audit log goes to logOut as JSON lines; stdout stays reserved for the protocol.
func NewServer(cfg Config, instructions string, logOut io.Writer) (*Server, error) {
	var roots *Roots
	opts := &mcp.ServerOptions{Instructions: instructions}
	if len(cfg.Roots) > 0 {
		var err error
		if roots, err = NewRoots(cfg.Roots); err != nil {
			return nil, err
		}
		if err := roots.checkOutside(cfg.StateDir); err != nil {
			return nil, err
		}
		roots.AddTemp(cfg.TempDirs, cfg.StateDir)
	} else {
		// Codex sends the folder of its session only to a server with this capability.
		opts.Capabilities = &mcp.ServerCapabilities{Logging: &mcp.LoggingCapabilities{}, Experimental: map[string]any{codexSandboxState: map[string]any{}}}
	}
	logger := slog.New(slog.NewJSONHandler(logOut, nil)).With("server", cfg.Name)
	opts.Logger = logger
	s := &Server{
		MCP:   mcp.NewServer(&mcp.Implementation{Name: cfg.Name, Version: cfg.Version}, opts),
		Cfg:   cfg,
		Roots: roots,
		log:   logger,
		tools: map[string]Tool{},
	}
	s.limit.Store(int64(cfg.MaxResponseBytes))
	s.MCP.AddReceivingMiddleware(s.wrapSchemaErrors)
	return s, nil
}

// Effect says what a tool may change. It sets the MCP annotations that clients use to decide
// when to ask the person, such as the "writes" approval mode of Codex.
type Effect int

const (
	ReadOnly    Effect = iota // changes nothing
	Additive                  // adds or changes, and the change can be undone
	Destructive               // may lose data or rewrite history
)

// Tool describes one tool.
type Tool struct {
	Name        string
	Title       string
	Description string
	Effect      Effect
	Idempotent  bool
	// Network marks a tool that talks to a remote, such as fetch or push.
	Network bool
	// Timeout replaces Config.Timeout for this tool when it is longer, for example a commit that
	// waits for a signing approval.
	Timeout time.Duration
}

// Call carries what a handler needs besides its input.
type Call struct {
	OperationID string
	Session     *mcp.ServerSession
	// answers are the client's answers to the questions that an earlier round of this call asked.
	answers mcp.InputResponseMap
	// asks are the questions for the person that the handler needs answered before it can go on.
	asks mcp.InputRequestMap
}

// CanAsk reports whether the client can put a form question to the person (elicitation).
func (c *Call) CanAsk() bool {
	if c.Session == nil {
		return false
	}
	p := c.Session.InitializeParams()
	if p == nil || p.Capabilities == nil || p.Capabilities.Elicitation == nil {
		return false
	}
	e := p.Capabilities.Elicitation
	return e.Form != nil || e.URL == nil
}

// Answer returns the person's answer to the question with the id key, when an earlier round of
// this call asked it.
func (c *Call) Answer(key string) (*mcp.ElicitResult, bool) {
	r, ok := c.answers[key]
	if !ok {
		return nil, false
	}
	res, ok := r.(*mcp.ElicitResult)
	if !ok || res == nil {
		// An answer of another kind, or one the client could not send, is no consent.
		return &mcp.ElicitResult{Action: "cancel"}, true
	}
	return res, true
}

// Ask puts a question to the person. The handler then fails the call as it would without consent;
// the server drops that result, asks the question, and runs the call again with the answer.
func (c *Call) Ask(key string, p *mcp.ElicitParams) {
	if c.asks == nil {
		c.asks = mcp.InputRequestMap{}
	}
	c.asks[key] = p
}

// Add registers a tool, unless the profile excludes it. schema comes from Schema[In](...).
func Add[In any](s *Server, t Tool, schema any, h func(context.Context, *Call, In) Result) {
	if s.Cfg.Profile == "read" && t.Effect != ReadOnly {
		return
	}
	s.tools[t.Name] = t
	destructive := t.Effect == Destructive
	network := t.Network
	tool := &mcp.Tool{
		Name:        t.Name,
		Description: t.Description,
		InputSchema: schema,
		Annotations: &mcp.ToolAnnotations{
			Title:           t.Title,
			ReadOnlyHint:    t.Effect == ReadOnly,
			DestructiveHint: &destructive,
			IdempotentHint:  t.Idempotent,
			OpenWorldHint:   &network,
		},
	}
	mcp.AddTool(s.MCP, tool, func(ctx context.Context, req *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
		s.chooseLimit(req.Session)
		if ask := s.askRoots(req); ask != nil {
			return ask, nil, nil
		}
		resp, call := s.run(ctx, t, req, func(ctx context.Context, call *Call) Result { return h(ctx, call, in) })
		if len(call.asks) > 0 {
			return &mcp.CallToolResult{InputRequests: call.asks}, nil, nil
		}
		return toolResult(resp), resp, nil
	})
}

// Tools lists the tools registered on the server, sorted by name. The profile has already left
// out the tools it excludes. A test uses it to check each tool against its Effect.
func (s *Server) Tools() []Tool {
	out := make([]Tool, 0, len(s.tools))
	for _, t := range s.tools {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// toolResult fills both result fields itself, because the SDK leaves them empty on an error
// result, and an agent must get the envelope in both cases.
func toolResult(resp Response) *mcp.CallToolResult {
	body, _ := json.Marshal(resp)
	return &mcp.CallToolResult{IsError: !resp.Success, StructuredContent: resp, Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}
}

// RequireDestructive fails unless the server was started with --allow-destructive. Tools call it
// for each option that may lose data, such as a forced push.
func (s *Server) RequireDestructive(what string) *Error {
	if s.Cfg.AllowDestructive {
		return nil
	}
	return Errorf(AuthorizationRequired, "%s is disabled by the server configuration; only the person can enable it by restarting the server with --allow-destructive", what)
}

// newCall makes the Call of a tool: a tool that can change something gets an operation id.
func newCall(t Tool, session *mcp.ServerSession) *Call {
	call := &Call{Session: session}
	if t.Effect != ReadOnly {
		call.OperationID = newOperationID()
	}
	return call
}

// finish builds the envelope of a result and writes its audit line. Every call ends here,
// including one that failed schema validation.
func (s *Server) finish(t Tool, call *Call, res Result, start time.Time) Response {
	resp := s.envelope(t, call, res)
	s.audit(t, call, res, resp, time.Since(start))
	return resp
}

func (s *Server) run(ctx context.Context, t Tool, req *mcp.CallToolRequest, h func(context.Context, *Call) Result) (resp Response, call *Call) {
	start := time.Now()
	call = newCall(t, req.Session)
	if req.Params != nil {
		call.answers = req.Params.InputResponses
	}
	timeout := s.Cfg.Timeout
	if t.Timeout > timeout {
		timeout = t.Timeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var res Result
	defer func() {
		if p := recover(); p != nil {
			s.log.Error("panic", "tool", t.Name, "operation_id", call.OperationID, "panic", fmt.Sprint(p), "stack", string(debug.Stack()))
			res = Fail("Internal error", Errorf(InternalError, "the server failed; the details are in its log"))
			call.asks = nil
		}
		resp = s.finish(t, call, res, start)
	}()
	if e := s.bind(req); e != nil {
		res = Fail("No project folder", e)
		return resp, call
	}
	res = h(ctx, call)
	res = mapContextErrors(ctx, res)
	if ctx.Err() != nil {
		call.asks = nil
	}
	return resp, call
}

// mapContextErrors reports a timeout or a cancellation with its own code, even when the handler
// returned no error: a walk that stops on the deadline returns what it found so far as a success,
// and the agent would read that as the whole answer. The handler often sees only the failed
// command, so the code replaces its errors too.
func mapContextErrors(ctx context.Context, res Result) Result {
	if ctx.Err() == nil || hasContextError(res) {
		return res
	}
	code := OperationCancelled
	msg := "the call was cancelled; the operation may be partly done, so check the state before you retry"
	summary := "Cancelled before the call finished"
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		code, msg, summary = OperationTimeout, "the call exceeded its time limit; the result may be incomplete and the operation partly done, so check the state before you retry", "Timed out"
	}
	res.Errors = []*Error{Errorf(code, "%s", msg)}
	res.Summary = summary
	return res
}

// hasContextError is true when the handler already reported the timeout or the cancellation with
// its own message, such as a lock wait that says nothing was changed.
func hasContextError(res Result) bool {
	for _, e := range res.Errors {
		if e.Code == OperationTimeout || e.Code == OperationCancelled {
			return true
		}
	}
	return false
}

func (s *Server) envelope(t Tool, call *Call, res Result) Response {
	resp := Response{
		Success:     len(res.Errors) == 0,
		Operation:   t.Name,
		OperationID: call.OperationID,
		Summary:     res.Summary,
		Data:        res.Data,
		Warnings:    res.Warnings,
		Errors:      res.Errors,
	}
	if w := s.versionWarning(); w != "" {
		resp.Warnings = append(resp.Warnings, w)
	}
	if resp.Warnings == nil {
		resp.Warnings = []string{}
	}
	if resp.Errors == nil {
		resp.Errors = []*Error{}
	}
	if resp.Summary == "" {
		resp.Summary = map[bool]string{true: "Done", false: "Failed"}[resp.Success]
	}
	body, err := json.Marshal(resp)
	if err != nil {
		s.log.Error("marshal", "tool", t.Name, "error", err.Error())
		return Response{Operation: t.Name, OperationID: call.OperationID, Summary: "Internal error", Warnings: []string{},
			Errors: []*Error{Errorf(InternalError, "the server could not encode its response")}}
	}
	if len(body) > s.MaxResponseBytes() {
		return s.tooLarge(t, resp, res, len(body))
	}
	return resp
}

// tooLarge handles a response over the size limit. A read-only tool fails, because the agent
// asked for the data and did not get it. A tool that changes something keeps its own outcome,
// success or errors, because the change ran and a failure invented here would make the agent
// repeat it; its data drops to the essentials and a warning tells the agent to check the state
// with a read tool. If the errors alone are over the limit, the first ones stay.
func (s *Server) tooLarge(t Tool, resp Response, res Result, size int) Response {
	resp.Data = nil
	if t.Effect == ReadOnly {
		resp.Errors = append(resp.Errors, Errorf(ResponseTooLarge,
			"the response has %d bytes, over the %d-byte limit; ask for less, for example fewer items, a line range, detail \"summary\" or a lower limit; the operation itself %s",
			size, s.MaxResponseBytes(), map[bool]string{true: "succeeded", false: "failed"}[resp.Success]))
		resp.Success = false
		return resp
	}
	resp.Data = res.Essentials
	outcome := "the changes that ran are done and the errors show what did not run, so do not repeat the call"
	if resp.Success {
		outcome = "the operation itself succeeded, so do not repeat it"
	}
	resp.Warnings = append(resp.Warnings, fmt.Sprintf(
		"RESPONSE_TOO_LARGE: the full response had %d bytes, over the %d-byte limit, so the details were dropped; %s; read the state with a read tool",
		size, s.MaxResponseBytes(), outcome))
	fits := func() bool { body, err := json.Marshal(resp); return err == nil && len(body) <= s.MaxResponseBytes() }
	for !fits() && len(resp.Errors) > 1 {
		resp.Errors = resp.Errors[:len(resp.Errors)/2]
	}
	if !fits() {
		resp.Data = nil
	}
	return resp
}

// audit writes one JSON line per call to the log. It records what was touched and how it ended,
// never arguments, content or messages.
func (s *Server) audit(t Tool, call *Call, res Result, resp Response, took time.Duration) {
	codes := make([]string, 0, len(resp.Errors))
	for _, e := range resp.Errors {
		codes = append(codes, string(e.Code))
	}
	resources := res.Resources
	if len(resources) > 20 {
		resources = append(resources[:20:20], fmt.Sprintf("... %d more", len(res.Resources)-20))
	}
	s.log.Info("tool_call",
		"operation_id", call.OperationID,
		"tool", t.Name,
		"effect", []string{"read_only", "additive", "destructive"}[t.Effect],
		"allow_destructive", s.Cfg.AllowDestructive,
		"resources", resources,
		"success", resp.Success,
		"error_codes", codes,
		"duration_ms", took.Milliseconds(),
	)
}

// wrapSchemaErrors puts the SDK's own input validation errors into the envelope, so the agent
// sees the same shape and the INVALID_ARGUMENT code for every failure.
func (s *Server) wrapSchemaErrors(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		result, err := next(ctx, method, req)
		call, ok := req.(*mcp.CallToolRequest)
		res, isTool := result.(*mcp.CallToolResult)
		if method != "tools/call" || !ok || !isTool || err != nil || !res.IsError || res.StructuredContent != nil {
			return result, err
		}
		var text []string
		for _, c := range res.Content {
			if t, ok := c.(*mcp.TextContent); ok {
				text = append(text, t.Text)
			}
		}
		// The failure goes through the same envelope and audit path as any other call, so a
		// write tool gets an operation id and an audit line.
		t, known := s.tools[call.Params.Name]
		if !known {
			t = Tool{Name: call.Params.Name}
		}
		s.chooseLimit(call.Session)
		failed := Fail("Invalid arguments", Errorf(InvalidArgument, "%s", strings.Join(text, "; ")))
		return toolResult(s.finish(t, newCall(t, call.Session), failed, time.Now())), nil
	}
}

func newOperationID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return "op_" + hex.EncodeToString(b)
}

// Run serves over stdio until the client closes the connection or the process gets SIGINT or
// SIGTERM. It is the whole main of a server after the tools are added.
func Run(s *Server) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	roots := []string{"from the client, on the first call"}
	if s.Roots != nil {
		roots = s.Roots.Dirs()
	}
	s.log.Info("start", "version", s.Cfg.Version, "roots", roots, "profile", s.Cfg.Profile, "allow_destructive", s.Cfg.AllowDestructive)
	err := s.MCP.Run(ctx, &mcp.StdioTransport{})
	if err != nil && ctx.Err() == nil && !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}
