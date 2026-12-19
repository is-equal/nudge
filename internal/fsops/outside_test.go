package fsops_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/is-equal/nudge/internal/contract"
	"github.com/is-equal/nudge/internal/fsops"
	"github.com/is-equal/nudge/internal/mcptest"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// person answers the questions of the server with the next answer of a script and keeps them.
type person struct {
	mu      sync.Mutex
	answers []func() (*mcp.ElicitResult, error)
	asked   []*mcp.ElicitParams
}

func (p *person) answer(q *mcp.ElicitParams) (*mcp.ElicitResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.asked = append(p.asked, q)
	if len(p.answers) == 0 {
		return &mcp.ElicitResult{Action: "decline"}, nil
	}
	next := p.answers[0]
	p.answers = p.answers[1:]
	return next()
}

func (p *person) questions() []*mcp.ElicitParams {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]*mcp.ElicitParams(nil), p.asked...)
}

func says(action string, content map[string]any) func() (*mcp.ElicitResult, error) {
	return func() (*mcp.ElicitResult, error) { return &mcp.ElicitResult{Action: action, Content: content}, nil }
}

var (
	allowOnce   = says("accept", map[string]any{"allow": true, "scope": "once"})
	allowFolder = says("accept", map[string]any{"allow": true, "scope": "folder"})
)

func askedEnv(t *testing.T, protocol string, answers ...func() (*mcp.ElicitResult, error)) (*env, *person) {
	t.Helper()
	p := &person{answers: answers}
	return newEnv(t, withClient(mcptest.ClientOptions{Elicit: p.answer, Protocol: protocol})), p
}

func readOutside(e *env, p string) mcptest.Reply {
	return e.c.Call("filesystem_read_files", map[string]any{"items": []any{ch("path", p)}})
}

func TestAPathOutsideTheProjectIsReadOnceWhenThePersonAllowsIt(t *testing.T) {
	t.Parallel()
	for _, protocol := range []string{"", "2025-06-18"} {
		e, p := askedEnv(t, protocol, allowOnce)
		note := filepath.Join(e.outside, "note.md")
		if err := writeFile(note, "hello\n"); err != nil {
			t.Fatal(err)
		}
		r := readOutside(e, note)
		if !r.Success {
			t.Fatalf("protocol %q: an allowed read must pass: %+v", protocol, r.Errors)
		}
		q := p.questions()
		if len(q) != 1 || q[0].Message != "filesystem-mcp: the agent asks to read "+note+", outside the project." {
			t.Fatalf("protocol %q: want one question that names the action and the path: %+v", protocol, q)
		}
		props := q[0].RequestedSchema.(map[string]any)["properties"].(map[string]any)
		if _, ok := props["scope"]; !ok {
			t.Fatalf("a plain path offers the folder for the session: %+v", props)
		}
		if r := readOutside(e, note); r.Success || len(p.questions()) != 2 {
			t.Fatalf("protocol %q: once means this call only, so the next call asks again and the default answer declines: %+v", protocol, r.Errors)
		}
	}
}

func TestAFolderAllowedForTheSessionCoversLaterCallsOfItsKindOnly(t *testing.T) {
	t.Parallel()
	e, p := askedEnv(t, "", allowFolder)
	notes := filepath.Join(e.outside, "notes")
	if err := os.Mkdir(notes, 0o755); err != nil {
		t.Fatal(err)
	}
	if r, _ := e.apply(changes(ch("op", "write", "path", filepath.Join(notes, "a.md"), "content", "a"))); !r.Success {
		t.Fatalf("an allowed write must pass: %+v", r.Errors)
	}
	if r, _ := e.apply(changes(ch("op", "write", "path", filepath.Join(notes, "sub", "b.md"), "content", "b"))); !r.Success {
		t.Fatalf("a write below the allowed folder needs no question: %+v", r.Errors)
	}
	if r := readOutside(e, filepath.Join(notes, "a.md")); !r.Success {
		t.Fatalf("a folder allowed for changes is readable too: %+v", r.Errors)
	}
	if n := len(p.questions()); n != 1 {
		t.Fatalf("want one question for the folder, got %d", n)
	}
	if r, _ := e.apply(changes(ch("op", "write", "path", filepath.Join(e.outside, "other.md"), "content", "x"))); r.Success {
		t.Fatal("a path beside the allowed folder must be asked again, and the default answer declines")
	}
	if got, _ := readFile(filepath.Join(notes, "sub", "b.md")); got != "b" {
		t.Fatalf("got %q", got)
	}
}

func TestOnlyAnAcceptWithAllowTrueIsConsent(t *testing.T) {
	t.Parallel()
	for name, answer := range map[string]func() (*mcp.ElicitResult, error){
		"decline":       says("decline", nil),
		"cancel":        says("cancel", nil),
		"allow false":   says("accept", map[string]any{"allow": false, "scope": "folder"}),
		"allow as text": says("accept", map[string]any{"allow": "true"}),
		"no content":    says("accept", nil),
		"client error":  func() (*mcp.ElicitResult, error) { return nil, errors.New("broken answer") },
	} {
		e, _ := askedEnv(t, "", answer)
		target := filepath.Join(e.outside, "a.md")
		r, err := e.c.TryCall(t.Context(), "filesystem_apply_changes", changes(ch("op", "write", "path", target, "content", "x")))
		if _, statErr := os.Stat(target); statErr == nil {
			t.Fatalf("%s: nothing may be written", name)
		}
		if err != nil {
			continue // the client failed the call itself, which is no consent either
		}
		got := message(t, r.Errors, contract.PathNotAllowed)
		if got != "change 0: the person did not allow changing this path outside the project; do not reach it another way, and ask the person if the task needs it" {
			t.Errorf("%s: got %q", name, got)
		}
	}
}

func TestAPathThatCanHoldSettingsIsAskedForEachCallAndHiddenFromWalks(t *testing.T) {
	t.Parallel()
	e, p := askedEnv(t, "", allowFolder, allowOnce)
	if err := writeFile(filepath.Join(e.outside, "a.md"), "needle\n"); err != nil {
		t.Fatal(err)
	}
	if err := writeFile(filepath.Join(e.outside, ".mcp.json"), "needle\n"); err != nil {
		t.Fatal(err)
	}
	s, ok := search(e, map[string]any{"mode": "text", "query": "needle", "path": e.outside})
	if !ok || len(s.Files) != 1 || s.Files[0] != filepath.Join(e.outside, "a.md") {
		t.Fatalf("a search of an allowed folder leaves .mcp.json out: %+v", s)
	}
	if r := readOutside(e, filepath.Join(e.outside, ".mcp.json")); !r.Success {
		t.Fatalf("the person allowed this very file: %+v", r.Errors)
	}
	q := p.questions()
	if len(q) != 2 || !strings.Contains(q[1].Message, "can hold credentials or the settings of an agent tool") {
		t.Fatalf("the folder grant must not cover .mcp.json: %+v", q)
	}
	if _, ok := q[1].RequestedSchema.(map[string]any)["properties"].(map[string]any)["scope"]; ok {
		t.Fatal("a path that can hold settings is never offered for the session")
	}
}

func TestTheBackupsOfTheServerAreNeverReachedAndNotAsked(t *testing.T) {
	t.Parallel()
	e, p := askedEnv(t, "", allowOnce)
	if err := os.MkdirAll(e.state, 0o755); err != nil {
		t.Fatal(err)
	}
	r := readOutside(e, filepath.Join(e.state, "x"))
	if got := message(t, r.Errors, contract.PathNotAllowed); !strings.Contains(got, "where the server keeps its backups") {
		t.Fatalf("got %q", got)
	}
	if len(p.questions()) != 0 {
		t.Fatal("the person is not asked for the backups")
	}
}

func TestALinkOutsideThatLeadsIntoTheProjectKeepsItsSecretFiles(t *testing.T) {
	t.Parallel()
	p := &person{answers: []func() (*mcp.ElicitResult, error){allowOnce}}
	e := newEnv(t, withNudge("secret_files:\n  - .env\n"), withClient(mcptest.ClientOptions{Elicit: p.answer}))
	e.put(".env", "TOKEN=x\n")
	link := filepath.Join(e.outside, "proj")
	if err := os.Symlink(e.root, link); err != nil {
		t.Fatal(err)
	}
	r := readOutside(e, filepath.Join(link, ".env"))
	if got := message(t, r.Errors, contract.PathNotAllowed); !strings.Contains(got, "secret file of the project") {
		t.Fatalf("got %q", got)
	}
	if len(p.questions()) != 0 {
		t.Fatal("a path of the project needs no question")
	}
}

func TestAChangeOutsideTheProjectHasABackupThatRestoresWithConsent(t *testing.T) {
	t.Parallel()
	e, p := askedEnv(t, "", allowOnce, allowOnce)
	target := filepath.Join(e.outside, "a.md")
	if err := writeFile(target, "one\n"); err != nil {
		t.Fatal(err)
	}
	r, d := e.apply(changes(ch("op", "edit", "path", target, "edits", edits("one", "two"), "expected_sha256", sum("one\n"))))
	if !r.Success || d.BackupID == "" {
		t.Fatalf("want the change with a backup: %+v", r.Errors)
	}
	if rr := e.c.Call("filesystem_restore_backup", map[string]any{"backup_id": d.BackupID}); !rr.Success {
		t.Fatalf("the restore asks and passes: %+v", rr.Errors)
	}
	if got, _ := readFile(target); got != "one\n" || len(p.questions()) != 2 {
		t.Fatalf("got %q after %d questions", got, len(p.questions()))
	}
}

func TestTheSensitivePathsOfTheHomeFolder(t *testing.T) {
	t.Parallel()
	home := "/home/ana"
	for p, want := range map[string]bool{
		"/home/ana/.ssh/id_ed25519":             true,
		"/home/ana/.aws/credentials":            true,
		"/home/ana/.claude/settings.json":       true,
		"/home/ana/.claude/settings.local.json": true,
		"/home/ana/.claude.json":                true,
		"/home/ana/.codex/config.toml":          true,
		"/home/ana/.zshrc":                      true,
		"/home/ana/.config/fish/config.fish":    true,
		"/home/ana/work/app/.mcp.json":          true,
		"/home/ana/.claude/projects/x/memo.md":  false,
		"/home/ana/.sshd/notes":                 false,
		"/home/ana/notes.md":                    false,
		"/srv/.zshrc":                           false,
	} {
		if got := fsops.SensitiveIn(home, filepath.FromSlash(p)); got != want {
			t.Errorf("%s: got %v, want %v", p, got, want)
		}
	}
}
