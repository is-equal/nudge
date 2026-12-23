package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/is-equal/nudge/internal/mcptest"
)

type applyReply struct {
	StructuredContent struct {
		Success bool `json:"success"`
		Errors  []struct {
			Code string `json:"code"`
		} `json:"errors"`
	} `json:"structuredContent"`
}

func apply(t *testing.T, p *mcptest.Proc, path, content, expected string) (ok bool, code string) {
	change := map[string]any{"op": "write", "path": path, "content": content, "expected_sha256": expected}
	raw := p.Request("tools/call", map[string]any{"name": "filesystem_apply_changes", "arguments": map[string]any{"changes": []any{change}}})
	var r applyReply
	if err := json.Unmarshal(raw, &r); err != nil {
		t.Errorf("bad reply: %v %s", err, raw)
		return false, ""
	}
	if len(r.StructuredContent.Errors) > 0 {
		code = r.StructuredContent.Errors[0].Code
	}
	return r.StructuredContent.Success, code
}

func TestTwoServerProcessesWithDifferentStateDirsWritingTheSameVersionNeverBothSucceed(t *testing.T) {
	bin := mcptest.Build(t, "test")
	root := t.TempDir()
	procs := make([]*mcptest.Proc, 2)
	for i := range procs {
		procs[i] = mcptest.Start(t, bin, "--root", root, "--state-dir", t.TempDir())
		procs[i].Initialize()
	}
	file := filepath.Join(root, "f.txt")
	for trial := 0; trial < 40; trial++ {
		base := strings.Repeat("v", 1+trial) + "\n"
		if err := os.WriteFile(file, []byte(base), 0o644); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256([]byte(base))
		hash := hex.EncodeToString(sum[:])
		var wg sync.WaitGroup
		start := make(chan struct{})
		oks, codes := make([]bool, 2), make([]string, 2)
		for i, p := range procs {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				oks[i], codes[i] = apply(t, p, "f.txt", "writer"+string(rune('0'+i))+"\n", hash)
			}()
		}
		close(start)
		wg.Wait()
		wins := 0
		for i := range oks {
			if oks[i] {
				wins++
			} else if codes[i] != "CONCURRENT_MODIFICATION" {
				t.Fatalf("trial %d: the loser must get CONCURRENT_MODIFICATION, got %q", trial, codes[i])
			}
		}
		if wins != 1 {
			t.Fatalf("trial %d: exactly one writer may win, %d did", trial, wins)
		}
	}
}

func TestDefaultReadOfALargeFitsTheResponseLimitOfClaudeCode(t *testing.T) {
	bin := mcptest.Build(t, "test")
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "big.txt"), []byte(strings.Repeat("a line of text, long enough to fill\n", 6000)), 0o644); err != nil {
		t.Fatal(err)
	}
	p := mcptest.Start(t, bin, "--root", root, "--state-dir", t.TempDir())
	p.Initialize()
	raw := p.Request("tools/call", map[string]any{"name": "filesystem_read_files", "arguments": map[string]any{"items": []any{map[string]any{"path": "big.txt"}}}})
	var r struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
		StructuredContent struct {
			Success bool `json:"success"`
		} `json:"structuredContent"`
	}
	if err := json.Unmarshal(raw, &r); err != nil || !r.StructuredContent.Success || len(r.Content) == 0 {
		t.Fatalf("the read must succeed: %v %.200s", err, raw)
	}
	if n := len([]rune(r.Content[0].Text)); n >= 50000 {
		t.Fatalf("the text result has %d characters; Claude Code saves a result over 50000 to a file", n)
	}
}

func TestTwoServerProcessesWithNestedRootsWritingTheSameFileNeverBothSucceed(t *testing.T) {
	bin := mcptest.Build(t, "test")
	outer := t.TempDir()
	if err := os.Mkdir(filepath.Join(outer, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	outerProc := mcptest.Start(t, bin, "--root", outer, "--state-dir", t.TempDir())
	innerProc := mcptest.Start(t, bin, "--root", filepath.Join(outer, "sub"), "--state-dir", t.TempDir())
	outerProc.Initialize()
	innerProc.Initialize()
	file := filepath.Join(outer, "sub", "f.txt")
	for trial := 0; trial < 40; trial++ {
		base := strings.Repeat("v", 1+trial) + "\n"
		if err := os.WriteFile(file, []byte(base), 0o644); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256([]byte(base))
		hash := hex.EncodeToString(sum[:])
		var wg sync.WaitGroup
		start := make(chan struct{})
		oks := make([]bool, 2)
		for i, w := range []struct {
			p    *mcptest.Proc
			path string
		}{{outerProc, "sub/f.txt"}, {innerProc, "f.txt"}} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				oks[i], _ = apply(t, w.p, w.path, "writer"+string(rune('0'+i))+"\n", hash)
			}()
		}
		close(start)
		wg.Wait()
		if oks[0] == oks[1] {
			t.Fatalf("trial %d: exactly one writer may win, got %v", trial, oks)
		}
	}
}
