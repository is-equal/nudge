package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/is-equal/nudge/mcp/internal/mcptest"
)

func TestServerAnswersTheHandshakeAndAToolCallAndKeepsStdoutForTheProtocol(t *testing.T) {
	bin := mcptest.Build(t, "9.9.9")
	root := t.TempDir() // not a repository, so the call fails with a code the agent can branch on
	p := mcptest.Start(t, bin, "--root", root, "--state-dir", t.TempDir())
	p.Initialize()
	var list struct {
		Tools []struct{ Name string } `json:"tools"`
	}
	if err := json.Unmarshal(p.Request("tools/list", map[string]any{}), &list); err != nil || len(list.Tools) != 43 {
		t.Fatalf("want 43 tools: %v %d", err, len(list.Tools))
	}
	raw := p.Request("tools/call", map[string]any{"name": "git_get_status", "arguments": map[string]any{}})
	var call struct {
		IsError           bool `json:"isError"`
		StructuredContent struct {
			Success   bool   `json:"success"`
			Operation string `json:"operation"`
			Errors    []struct {
				Code string `json:"code"`
			} `json:"errors"`
		} `json:"structuredContent"`
	}
	if err := json.Unmarshal(raw, &call); err != nil || !call.IsError || call.StructuredContent.Success ||
		call.StructuredContent.Operation != "git_get_status" || len(call.StructuredContent.Errors) != 1 || call.StructuredContent.Errors[0].Code != "REPOSITORY_NOT_FOUND" {
		t.Fatalf("want REPOSITORY_NOT_FOUND in the envelope: %v %s", err, raw)
	}
	stderr := p.Finish()
	if !strings.Contains(stderr, `"msg":"tool_call"`) || !strings.Contains(stderr, "git_get_status") {
		t.Fatalf("the audit log goes to stderr: %q", stderr)
	}
	for _, line := range p.Stdout {
		if strings.Contains(line, `"msg":"tool_call"`) {
			t.Fatalf("an audit line leaked to stdout: %s", line)
		}
	}
}

func TestBadFlagsExitWithCode2AndVersionPrintsTheVersion(t *testing.T) {
	bin := mcptest.Build(t, "9.9.9")
	root := t.TempDir()
	for name, args := range map[string][]string{
		"bad profile":         {"--root", root, "--profile", "bad"},
		"response limit":      {"--root", root, "--max-response-bytes", "100"},
		"missing root":        {"--root", root + "/missing"},
		"state dir in a root": {"--root", root, "--state-dir", root + "/state"},
		"unknown flag":        {"--root", root, "--nope"},
	} {
		if code, stdout, _ := mcptest.Exit(t, bin, args...); code != 2 || stdout != "" {
			t.Errorf("%s: want exit code 2 and an empty stdout, got %d %q", name, code, stdout)
		}
	}
	code, stdout, stderr := mcptest.Exit(t, bin, "--version")
	if code != 0 || stdout != "" || !strings.Contains(stderr, "git-mcp 9.9.9") {
		t.Fatalf("--version: code %d stdout %q stderr %q", code, stdout, stderr)
	}
}
