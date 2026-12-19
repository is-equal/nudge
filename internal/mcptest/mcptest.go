// Package mcptest connects a real MCP client to a server in memory, so tests call the tools
// through the protocol, the same way an agent does.
package mcptest

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/is-equal/nudge/internal/contract"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Client is a connected test client.
type Client struct {
	t       *testing.T
	session *mcp.ClientSession
}

// Reply is a decoded response envelope. Data stays raw; decode it with DataInto.
type Reply struct {
	Success     bool             `json:"success"`
	Operation   string           `json:"operation"`
	OperationID string           `json:"operation_id"`
	Summary     string           `json:"summary"`
	Data        json.RawMessage  `json:"data"`
	Warnings    []string         `json:"warnings"`
	Errors      []contract.Error `json:"errors"`
	IsError     bool             `json:"-"`
}

// Config returns a config for tests with the given roots and the default limits.
func Config(name string, roots ...string) contract.Config {
	return contract.Config{Name: name, Version: "test", Roots: roots, Profile: "write", Timeout: 30 * time.Second,
		MaxResponseBytes: 48 * 1024}
}

// Connect starts the server in memory and returns a client. The audit log is discarded unless
// the test passes its own writer to contract.NewServer.
func Connect(t *testing.T, s *contract.Server) *Client {
	t.Helper()
	return ConnectWith(t, s, ClientOptions{})
}

// ClientOptions shape the test client as a real one: its name, which picks the response limit,
// and the roots it offers. NoRoots leaves out the roots capability, as Codex does.
type ClientOptions struct {
	Name    string
	Roots   []string
	NoRoots bool
	// Protocol is the protocol version the client asks for; empty means the newest.
	Protocol string
	// Elicit, when set, makes the client offer elicitation and answer each question with it.
	Elicit func(*mcp.ElicitParams) (*mcp.ElicitResult, error)
}

// ConnectWith is Connect with a client shaped by o.
func ConnectWith(t *testing.T, s *contract.Server, o ClientOptions) *Client {
	t.Helper()
	ctx := context.Background()
	ct, st := mcp.NewInMemoryTransports()
	ss, err := s.MCP.Connect(ctx, st, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	if o.Name == "" {
		o.Name = "test"
	}
	var opts *mcp.ClientOptions
	if o.NoRoots {
		opts = &mcp.ClientOptions{Capabilities: &mcp.ClientCapabilities{}}
	}
	if o.Elicit != nil {
		if opts == nil {
			opts = &mcp.ClientOptions{}
		}
		opts.ElicitationHandler = func(_ context.Context, r *mcp.ElicitRequest) (*mcp.ElicitResult, error) { return o.Elicit(r.Params) }
	}
	client := mcp.NewClient(&mcp.Implementation{Name: o.Name, Version: "test"}, opts)
	for _, r := range o.Roots {
		client.AddRoots(&mcp.Root{URI: FileURI(r)})
	}
	cs, err := client.Connect(ctx, ct, &mcp.ClientSessionOptions{ProtocolVersion: o.Protocol})
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { cs.Close(); ss.Close() })
	return &Client{t: t, session: cs}
}

// Discard is an audit log writer for tests that do not check the log.
var Discard io.Writer = io.Discard

// Call calls a tool and decodes its envelope. It fails the test on a protocol error.
func (c *Client) Call(tool string, args map[string]any) Reply {
	c.t.Helper()
	return c.CallContext(context.Background(), tool, args)
}

// CallContext is Call with a context. Cancelling it makes the client send a cancellation to the
// server and return the context error at once with an empty Reply, so the test then reads the
// audit log for the outcome.
func (c *Client) CallContext(ctx context.Context, tool string, args map[string]any) Reply {
	c.t.Helper()
	r, err := c.TryCall(ctx, tool, args)
	if err != nil && ctx.Err() == nil {
		c.t.Fatalf("call %s: %v", tool, err)
	}
	return r
}

// FileURI turns a local path into a file URI.
func FileURI(p string) string {
	p = filepath.ToSlash(p)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return (&url.URL{Scheme: "file", Path: p}).String()
}

// CallMeta is Call with request metadata, such as the session folder that Codex sends.
func (c *Client) CallMeta(tool string, args map[string]any, meta map[string]any) Reply {
	c.t.Helper()
	res, err := c.session.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: args, Meta: meta})
	if err != nil {
		c.t.Fatalf("call %s: %v", tool, err)
	}
	return decode(c.t, res)
}

func decode(t *testing.T, res *mcp.CallToolResult) Reply {
	t.Helper()
	body, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var r Reply
	if err := json.Unmarshal(body, &r); err != nil {
		t.Fatalf("response is not an envelope: %s", body)
	}
	r.IsError = res.IsError
	return r
}

// InitializeResult is what the server answered to initialize, such as its capabilities.
func (c *Client) InitializeResult() *mcp.InitializeResult {
	return c.session.InitializeResult()
}

// TryCall calls a tool and returns an error instead of failing the test, so a goroutine can use
// it: t.Fatal must run only in the goroutine of the test.
func (c *Client) TryCall(ctx context.Context, tool string, args map[string]any) (Reply, error) {
	res, err := c.session.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		return Reply{}, fmt.Errorf("protocol error: %w", err)
	}
	body, err := json.Marshal(res.StructuredContent)
	if err != nil {
		return Reply{}, err
	}
	var r Reply
	if err := json.Unmarshal(body, &r); err != nil {
		return Reply{}, fmt.Errorf("response is not an envelope: %s", body)
	}
	r.IsError = res.IsError
	return r, nil
}

// Tools lists the registered tools.
func (c *Client) Tools() []*mcp.Tool {
	c.t.Helper()
	res, err := c.session.ListTools(context.Background(), nil)
	if err != nil {
		c.t.Fatalf("list tools: %v", err)
	}
	return res.Tools
}

// DataInto decodes Data into v.
func (r Reply) DataInto(t *testing.T, v any) {
	t.Helper()
	if err := json.Unmarshal(r.Data, v); err != nil {
		t.Fatalf("decode data of %s: %v: %s", r.Operation, err, r.Data)
	}
}

// HasError reports whether the reply carries an error with the code.
func (r Reply) HasError(code contract.Code) bool {
	for _, e := range r.Errors {
		if e.Code == code {
			return true
		}
	}
	return false
}
