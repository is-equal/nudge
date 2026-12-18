package fsops_test

import (
	"fmt"
	"strings"
	"testing"
)

// Claude Code saves a text result over 50000 characters to a file instead of showing it, so the
// default answer of every read tool must stay below that.
const claudeCodeLimit = 50000

func TestDefaultAnswersOfTheReadToolsFitTheLimitOfClaudeCode(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	line := strings.Repeat("a line of text with a needle in it ", 4) + "\n"
	for i := 0; i < 600; i++ {
		e.put(fmt.Sprintf("dir/file_with_a_rather_long_name_%04d.txt", i), strings.Repeat(line, 20))
	}
	e.put("big.txt", strings.Repeat(line, 3000))
	calls := map[string]map[string]any{
		"filesystem_read_files":     {"items": []any{map[string]any{"path": "big.txt"}, map[string]any{"path": "dir/file_with_a_rather_long_name_0001.txt"}}},
		"filesystem_list_directory": {"path": "dir"},
		"filesystem_search":         {"mode": "text", "query": "needle"},
		"filesystem_diff":           {"left": "big.txt", "right": "dir/file_with_a_rather_long_name_0001.txt", "detail": "patch"},
	}
	for tool, args := range calls {
		r := e.c.Call(tool, args)
		if !r.Success {
			t.Errorf("%s: the default answer must succeed, got %+v", tool, r.Errors)
		}
		if n := len([]rune(string(r.Data))); n >= claudeCodeLimit {
			t.Errorf("%s: the answer has %d characters", tool, n)
		}
	}
}
