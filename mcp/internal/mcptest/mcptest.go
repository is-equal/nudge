// Package mcptest connects a real MCP client to a server in memory, so tests call the tools
// through the protocol, the same way an agent does.
package mcptest

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"testing"
	"time"

	"github.com/is-equal/nudge/mcp/internal/contract"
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
	ctx := context.Background()
	ct, st := mcp.NewInMemoryTransports()
	ss, err := s.MCP.Connect(ctx, st, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "test"}, nil).Connect(ctx, ct, nil)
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
