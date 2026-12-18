package fsops_test

import (
	"strings"
	"testing"

	"github.com/is-equal/nudge/mcp/internal/contract"
)

func TestReadingToolsRefuseAnyPathInsideDotGitAndPointToGitMCP(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put(".git/config", "[remote]\n\turl = https://token@example.com/x.git\n")
	e.put("ok.txt", "ok\n")
	calls := map[string]map[string]any{
		"filesystem_read_files":     {"items": []any{map[string]any{"path": ".git/config"}}},
		"filesystem_list_directory": {"path": ".git"},
		"filesystem_get_metadata":   {"paths": []any{".GIT/config"}},
		"filesystem_search":         {"mode": "text", "query": "token", "path": ".git"},
		"filesystem_diff":           {"left": ".git/config", "right": "ok.txt"},
		"filesystem_create_backup":  {"paths": []any{".git/config"}},
	}
	for tool, args := range calls {
		r := e.c.Call(tool, args)
		if r.Success || !r.HasError(contract.PathNotAllowed) {
			t.Errorf("%s: want PATH_NOT_ALLOWED, got %+v", tool, r.Errors)
			continue
		}
		if !strings.Contains(r.Errors[0].Message, "git-mcp") || strings.Contains(string(r.Data), "token@") {
			t.Errorf("%s: the message must point to git-mcp and leak nothing: %+v %s", tool, r.Errors, r.Data)
		}
	}
}

func TestListAndSearchNeverEnterDotGitEvenWhenExcludeDirsLeavesItOut(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put(".git/config", "needle token\n")
	e.put("a.txt", "needle\n")
	l := decode[listData](t, e.c.Call("filesystem_list_directory", map[string]any{"depth": 3, "exclude_dirs": []any{"node_modules"}}))
	if want := []string{"a.txt"}; !equal(paths(l), want) {
		t.Fatalf("list: want %v, got %v", want, paths(l))
	}
	r := e.c.Call("filesystem_search", map[string]any{"mode": "text", "query": "needle", "exclude_dirs": []any{"node_modules"}})
	if strings.Contains(string(r.Data), ".git") || !strings.Contains(string(r.Data), "a.txt") {
		t.Fatalf("search must skip .git: %s", r.Data)
	}
}
