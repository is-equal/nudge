package fsops_test

import (
	"testing"
	"time"

	"github.com/is-equal/nudge/mcp/internal/contract"
)

func timedOutEnv(t *testing.T) *env {
	e := newEnv(t, withConfig(func(c *contract.Config) { c.Timeout = time.Nanosecond }))
	e.put("a.txt", "needle")
	e.put("sub/b.txt", "needle")
	return e
}

func TestSearchThatStoppedOnTheTimeLimitSaysSoInsteadOfFindingNothing(t *testing.T) {
	t.Parallel()
	e := timedOutEnv(t)
	r := e.c.Call("filesystem_search", map[string]any{"mode": "text", "query": "needle"})
	if r.Success || !r.HasError(contract.OperationTimeout) {
		t.Fatalf("want OPERATION_TIMEOUT, got success=%v summary=%q", r.Success, r.Summary)
	}
	if !decode[searchData](t, r).Truncated {
		t.Fatalf("the data must say it stopped: %s", r.Data)
	}
}

func TestListThatStoppedOnTheTimeLimitSaysSoInsteadOfListingNothing(t *testing.T) {
	t.Parallel()
	e := timedOutEnv(t)
	r := e.c.Call("filesystem_list_directory", map[string]any{"depth": 2})
	if r.Success || !r.HasError(contract.OperationTimeout) {
		t.Fatalf("want OPERATION_TIMEOUT, got success=%v summary=%q", r.Success, r.Summary)
	}
	if !decode[listData](t, r).Truncated {
		t.Fatalf("the data must say it stopped: %s", r.Data)
	}
}
