package mcptest

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Build compiles the main package in the current directory into a temp dir and returns the path
// of the binary. version is set through -ldflags, so a test can check what --version prints.
func Build(t *testing.T, version string) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "server")
	out, err := exec.Command("go", "build", "-ldflags", "-X main.version="+version, "-o", bin, ".").CombinedOutput()
	if err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return bin
}

// Exit runs the binary with the arguments to the end and returns its exit code and its output.
func Exit(t *testing.T, bin string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	cmd := exec.Command(bin, args...)
	var so, se bytes.Buffer
	cmd.Stdout, cmd.Stderr = &so, &se
	done := make(chan error, 1)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return ee.ExitCode(), so.String(), se.String()
		}
		if err != nil {
			t.Fatal(err)
		}
		return 0, so.String(), se.String()
	case <-time.After(30 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatalf("%s %v did not exit", bin, args)
		return -1, "", ""
	}
}

// Proc is a server process that a test talks to over stdio, in raw JSON-RPC lines, so it can check
// that stdout holds nothing else.
type Proc struct {
	t      *testing.T
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	out    *bufio.Reader
	Stdout []string // every line the server wrote to stdout
	stderr bytes.Buffer
	nextID int
}

// Start runs the binary with the arguments and keeps its pipes open.
func Start(t *testing.T, bin string, args ...string) *Proc {
	t.Helper()
	p := &Proc{t: t, cmd: exec.Command(bin, args...)}
	var err error
	if p.stdin, err = p.cmd.StdinPipe(); err != nil {
		t.Fatal(err)
	}
	so, err := p.cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	p.out = bufio.NewReader(so)
	p.cmd.Stderr = &p.stderr
	if err := p.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.cmd.Process.Kill(); _ = p.cmd.Wait() })
	return p
}

func (p *Proc) send(v any) {
	p.t.Helper()
	body, _ := json.Marshal(v)
	if _, err := p.stdin.Write(append(body, '\n')); err != nil {
		p.t.Fatalf("write to the server: %v", err)
	}
}

// Notify sends a notification.
func (p *Proc) Notify(method string, params any) {
	p.t.Helper()
	p.send(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
}

// Request sends a request and returns the result of its response. It fails the test when a
// stdout line is not a JSON-RPC message.
func (p *Proc) Request(method string, params any) json.RawMessage {
	p.t.Helper()
	p.nextID++
	id := p.nextID
	p.send(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	deadline := time.AfterFunc(30*time.Second, func() { _ = p.cmd.Process.Kill() })
	defer deadline.Stop()
	for {
		line, err := p.out.ReadString('\n')
		if err != nil {
			p.t.Fatalf("the server closed stdout before it answered %s: %v; stderr: %s", method, err, p.stderr.String())
		}
		line = strings.TrimRight(line, "\r\n")
		p.Stdout = append(p.Stdout, line)
		var msg struct {
			JSONRPC string          `json:"jsonrpc"`
			ID      *int            `json:"id"`
			Result  json.RawMessage `json:"result"`
			Error   json.RawMessage `json:"error"`
		}
		if err := json.Unmarshal([]byte(line), &msg); err != nil || msg.JSONRPC != "2.0" {
			p.t.Fatalf("stdout holds a line that is not JSON-RPC: %q", line)
		}
		if msg.ID != nil && *msg.ID == id {
			if msg.Error != nil {
				p.t.Fatalf("%s failed: %s", method, msg.Error)
			}
			return msg.Result
		}
	}
}

// Initialize does the MCP handshake.
func (p *Proc) Initialize() {
	p.t.Helper()
	p.Request("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{},
		"clientInfo": map[string]any{"name": "test", "version": "1"}})
	p.Notify("notifications/initialized", map[string]any{})
}

// Finish closes stdin, waits for the server to exit and returns its stderr.
func (p *Proc) Finish() string {
	p.t.Helper()
	_ = p.stdin.Close()
	rest, _ := io.ReadAll(p.out)
	for _, line := range strings.Split(strings.TrimSpace(string(rest)), "\n") {
		if line != "" {
			p.Stdout = append(p.Stdout, line)
		}
	}
	done := make(chan struct{})
	go func() { _ = p.cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		_ = p.cmd.Process.Kill()
		p.t.Fatal("the server did not exit when stdin closed")
	}
	return p.stderr.String()
}
