package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/is-equal/nudge/mcp/internal/mcptest"
)

func TestServerAnswersTheHandshakeAndAToolCallAndKeepsStdoutForTheProtocol(t *testing.T) {
	bin := mcptest.Build(t, "9.9.9")
	root := t.TempDir()
	if err := os.WriteFile(root+"/a.txt", []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	p := mcptest.Start(t, bin, "--root", root, "--state-dir", t.TempDir())
	p.Initialize()
	var list struct {
		Tools []struct{ Name string } `json:"tools"`
	}
	if err := json.Unmarshal(p.Request("tools/list", map[string]any{}), &list); err != nil || len(list.Tools) != 9 {
		t.Fatalf("want 9 tools: %v %+v", err, list)
	}
	raw := p.Request("tools/call", map[string]any{"name": "filesystem_list_directory", "arguments": map[string]any{}})
	var call struct {
		IsError           bool `json:"isError"`
		StructuredContent struct {
			Success bool `json:"success"`
			Data    struct {
				Entries []struct{ Path string } `json:"entries"`
			} `json:"data"`
		} `json:"structuredContent"`
	}
	if err := json.Unmarshal(raw, &call); err != nil || call.IsError || !call.StructuredContent.Success ||
		len(call.StructuredContent.Data.Entries) != 1 || call.StructuredContent.Data.Entries[0].Path != "a.txt" {
		t.Fatalf("want the listing of a.txt: %v %s", err, raw)
	}
	stderr := p.Finish()
	if !strings.Contains(stderr, `"msg":"tool_call"`) || !strings.Contains(stderr, "filesystem_list_directory") {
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
	if code != 0 || stdout != "" || !strings.Contains(stderr, "filesystem-mcp 9.9.9") {
		t.Fatalf("--version: code %d stdout %q stderr %q", code, stdout, stderr)
	}
}
