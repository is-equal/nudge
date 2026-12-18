package contract_test

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/is-equal/nudge/mcp/internal/contract"
	"github.com/is-equal/nudge/mcp/internal/mcptest"
)

// lineLog is an audit log writer that tells a test when a line with a marker was written.
type lineLog struct {
	mu     sync.Mutex
	buf    bytes.Buffer
	marker string
	seen   chan struct{}
	once   sync.Once
}

func newLineLog(marker string) *lineLog { return &lineLog{marker: marker, seen: make(chan struct{})} }

func (l *lineLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.buf.Write(p)
	if strings.Contains(l.buf.String(), l.marker) {
		l.once.Do(func() { close(l.seen) })
	}
	return len(p), nil
}

func (l *lineLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

type noIn struct{}

func TestHandlerThatStoppedOnTimeoutWithoutAnErrorStillReportsTheTimeout(t *testing.T) {
	cfg := mcptest.Config("t", t.TempDir())
	cfg.Timeout = 20 * time.Millisecond
	s, err := contract.NewServer(cfg, "", &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	contract.Add(s, contract.Tool{Name: "test_scan", Effect: contract.ReadOnly}, contract.Schema[noIn](),
		func(ctx context.Context, c *contract.Call, in noIn) contract.Result {
			<-ctx.Done() // a walk that stops on the deadline and returns what it has
			return contract.OK("Found 0 matches", map[string]any{"truncated": false})
		})
	r := mcptest.Connect(t, s).Call("test_scan", nil)
	if r.Success || !r.HasError(contract.OperationTimeout) || !r.Errors[0].Retryable {
		t.Fatalf("want OPERATION_TIMEOUT, got success=%v errors=%+v summary=%q", r.Success, r.Errors, r.Summary)
	}
}

func TestClientCancelIsRecordedAsOperationCancelledEvenWhenTheHandlerReturnsNoError(t *testing.T) {
	log := newLineLog(`"msg":"tool_call"`)
	s, err := contract.NewServer(mcptest.Config("t", t.TempDir()), "", log)
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	contract.Add(s, contract.Tool{Name: "test_scan", Effect: contract.ReadOnly}, contract.Schema[noIn](),
		func(ctx context.Context, c *contract.Call, in noIn) contract.Result {
			close(started)
			<-ctx.Done()
			return contract.OK("Found 0 matches", nil)
		})
	c := mcptest.Connect(t, s)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-started
		cancel()
	}()
	// The client returns at once on cancel, so the outcome is read from the audit log.
	c.CallContext(ctx, "test_scan", nil)
	select {
	case <-log.seen:
	case <-time.After(10 * time.Second):
		t.Fatal("no audit line after the cancel")
	}
	if got := log.String(); !strings.Contains(got, `"success":false`) || !strings.Contains(got, "OPERATION_CANCELLED") {
		t.Fatalf("want a failed audit line with OPERATION_CANCELLED, got %s", got)
	}
}

func TestSchemaFailureOnAWriteToolHasAnOperationIDAndAnAuditLine(t *testing.T) {
	var log bytes.Buffer
	c := mcptest.Connect(t, newServer(t, mcptest.Config("t", t.TempDir()), &log))
	r := c.Call("test_wipe", map[string]any{"items": []string{"a"}, "surprise": 1})
	if r.Success || !r.HasError(contract.InvalidArgument) || !strings.HasPrefix(r.OperationID, "op_") {
		t.Fatalf("want INVALID_ARGUMENT with an operation id, got %+v", r)
	}
	line := log.String()
	for _, want := range []string{`"msg":"tool_call"`, `"tool":"test_wipe"`, `"operation_id":"` + r.OperationID + `"`, `"effect":"destructive"`, "INVALID_ARGUMENT", `"success":false`} {
		if !strings.Contains(line, want) {
			t.Errorf("the audit log misses %s: %s", want, line)
		}
	}
}

func TestSchemaFailureOnAReadToolHasNoOperationIDButIsAudited(t *testing.T) {
	var log bytes.Buffer
	c := mcptest.Connect(t, newServer(t, mcptest.Config("t", t.TempDir()), &log))
	r := c.Call("test_echo", map[string]any{"items": []string{}})
	if !r.HasError(contract.InvalidArgument) || r.OperationID != "" || !strings.Contains(log.String(), `"tool":"test_echo"`) {
		t.Fatalf("want a read failure with no operation id and an audit line, got %+v log=%s", r, log.String())
	}
}

func TestOversizedResponseOfASucceededWriteStaysASuccessWithAWarning(t *testing.T) {
	cfg := mcptest.Config("t", t.TempDir())
	cfg.AllowDestructive = true
	s, err := contract.NewServer(cfg, "", &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	contract.Add(s, contract.Tool{Name: "test_write", Effect: contract.Additive}, contract.Schema[noIn](),
		func(ctx context.Context, c *contract.Call, in noIn) contract.Result {
			res := contract.OK("wrote", strings.Repeat("x", 300000))
			res.Essentials = map[string]any{"backup_id": "bk_1"}
			return res
		})
	r := mcptest.Connect(t, s).Call("test_write", nil)
	if !r.Success || r.IsError || len(r.Errors) != 0 || !strings.HasPrefix(r.OperationID, "op_") {
		t.Fatalf("a write that succeeded must stay a success, got success=%v errors=%+v", r.Success, r.Errors)
	}
	if len(r.Warnings) != 1 || !strings.Contains(r.Warnings[0], "RESPONSE_TOO_LARGE") || !strings.Contains(r.Warnings[0], "succeeded") {
		t.Fatalf("want one RESPONSE_TOO_LARGE warning, got %v", r.Warnings)
	}
	if string(r.Data) != `{"backup_id":"bk_1"}` {
		t.Fatalf("want only the essentials in data, got %s", r.Data)
	}
}

func TestOversizedResponseOfASucceededWriteWithoutEssentialsHasNullData(t *testing.T) {
	cfg := mcptest.Config("t", t.TempDir())
	cfg.AllowDestructive = true
	r := mcptest.Connect(t, newServer(t, cfg, &bytes.Buffer{})).Call("test_wipe", map[string]any{"items": []string{"a", "b", "c"}})
	if !r.Success || string(r.Data) != "null" || len(r.Warnings) != 1 || !strings.Contains(r.Warnings[0], "RESPONSE_TOO_LARGE") {
		t.Fatalf("want success with null data and a warning, got success=%v data=%s warnings=%v", r.Success, r.Data, r.Warnings)
	}
}
