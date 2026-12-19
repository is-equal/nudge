package fsops_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/is-equal/nudge/internal/contract"
	"github.com/is-equal/nudge/internal/fsops"
)

const secretValue = "TOKEN=s3cr3t-value"

const secretYAML = `secret_files:
  - .env
  - .env.*
  - "!.env.example"
  - secrets/**
  - "*.pem"
`

// secretEnv is a project whose nudge.yaml protects .env files, a secrets folder and keys.
func secretEnv(t *testing.T) *env {
	e := newEnv(t, withConfig(allowDestructive), withNudge(secretYAML))
	e.put(".env", secretValue)
	e.put("app/.env.local", secretValue)
	e.put("app/.ENV", secretValue)
	e.put("secrets/db/password.txt", secretValue)
	e.put("keys/server.pem", secretValue)
	e.put(".env.example", "TOKEN=")
	e.put("app/main.go", "package main // TOKEN")
	e.put("box/notes.txt", "notes")
	e.link("innocent.txt", ".env")
	e.link("vault", "secrets")
	return e
}

func noSecret(t *testing.T, what string, data []byte) {
	t.Helper()
	if strings.Contains(string(data), "s3cr3t") {
		t.Errorf("%s: the secret is in the answer: %s", what, data)
	}
}

func TestNoReadToolReturnsTheContentOfASecretFile(t *testing.T) {
	t.Parallel()
	e := secretEnv(t)
	for _, p := range []string{".env", "app/.env.local", "app/.ENV", "secrets/db/password.txt", "keys/server.pem", "innocent.txt", "vault/db/password.txt"} {
		r := e.c.Call("filesystem_read_files", map[string]any{"items": []any{ch("path", p)}})
		noSecret(t, "read "+p, r.Data)
		if !containsText(r, string(contract.PathNotAllowed)) || !containsText(r, "secret file") {
			t.Errorf("read %s: want PATH_NOT_ALLOWED for a secret file: %s", p, r.Data)
		}
	}
	for _, mode := range []string{"text", "regex"} {
		for _, out := range []string{"files", "count", "content"} {
			r := e.c.Call("filesystem_search", map[string]any{"mode": mode, "query": "TOKEN", "output_mode": out, "include_ignored": true})
			noSecret(t, "search "+mode+" "+out, r.Data)
			if !containsText(r, "app/main.go") || containsText(r, "password.txt") || containsText(r, `"app/.env.local"`) {
				t.Errorf("search %s %s: want only the files that are not secret: %s", mode, out, r.Data)
			}
			if !strings.Contains(strings.Join(r.Warnings, " "), "secret files") {
				t.Errorf("search %s %s: want a warning that secret files were left out: %v", mode, out, r.Warnings)
			}
		}
	}
	r := e.c.Call("filesystem_diff", map[string]any{"left": ".env", "right": ".env.example", "detail": "patch"})
	noSecret(t, "diff of files", r.Data)
	if r.Success || !r.HasError(contract.PathNotAllowed) {
		t.Errorf("diff of a secret file: want PATH_NOT_ALLOWED: %s", r.Data)
	}
	e.put("copy/.env", "TOKEN=other-s3cr3t")
	r = e.c.Call("filesystem_diff", map[string]any{"left": "app", "right": "copy", "detail": "patch"})
	noSecret(t, "diff of folders", r.Data)
	r = e.c.Call("filesystem_get_metadata", map[string]any{"paths": []string{".env"}, "include_sha256": true})
	if containsText(r, sum(secretValue)) || !containsText(r, `"protected":true`) {
		t.Errorf("metadata of a secret file: want it protected and without its hash: %s", r.Data)
	}
}

func TestAListingShowsASecretFileByNameMarkedProtected(t *testing.T) {
	t.Parallel()
	e := secretEnv(t)
	r := e.c.Call("filesystem_list_directory", map[string]any{"path": "app"})
	noSecret(t, "list", r.Data)
	for _, want := range []string{`"path":"app/.env.local"`, `"protected":true`, `"path":"app/main.go"`} {
		if !containsText(r, want) {
			t.Errorf("list: want %s: %s", want, r.Data)
		}
	}
	r = e.c.Call("filesystem_list_directory", map[string]any{"path": "vault", "depth": 3})
	if !containsText(r, `"path":"vault/db/password.txt"`) || !containsText(r, `"protected":true`) {
		t.Errorf("list from a symlinked folder: want the secret marked protected: %s", r.Data)
	}
	r = e.c.Call("filesystem_search", map[string]any{"mode": "name", "query": ".env"})
	if !containsText(r, ".env.local") {
		t.Errorf("a name search shows secret files by name: %s", r.Data)
	}
}

func TestAnExceptionAndAFileThatIsNotSecretStayUsable(t *testing.T) {
	t.Parallel()
	e := secretEnv(t)
	r := e.c.Call("filesystem_read_files", map[string]any{"items": []any{ch("path", ".env.example"), ch("path", "app/main.go")}})
	if !r.Success || !containsText(r, "TOKEN=") || !containsText(r, "package main") {
		t.Errorf("want both files read: %s", r.Data)
	}
	if res, _ := e.apply(changes(ch("op", "edit", "path", ".env.example", "edits", edits("TOKEN=", "TOKEN=\nURL=")))); !res.Success {
		t.Errorf("an exception can be written: %+v", res.Errors)
	}
}

func TestEveryChangeOfASecretFileIsRefusedAndNothingChanges(t *testing.T) {
	t.Parallel()
	cases := map[string]map[string]any{
		"write":          ch("op", "write", "path", ".env", "content", "x"),
		"write new":      ch("op", "write", "path", "app/.env.production", "content", "x"),
		"write through":  ch("op", "write", "path", "innocent.txt", "content", "x"),
		"edit":           ch("op", "edit", "path", ".env", "edits", edits("TOKEN", "X")),
		"patch":          ch("op", "patch", "path", ".env", "patch", "@@ -1,1 +1,1 @@\n-TOKEN=s3cr3t-value\n+X\n"),
		"move source":    ch("op", "move", "path", ".env", "to", "leak.txt"),
		"move target":    ch("op", "move", "path", "box/notes.txt", "to", "secrets/notes.txt"),
		"copy source":    ch("op", "copy", "path", "keys/server.pem", "to", "leak.txt"),
		"copy through":   ch("op", "copy", "path", "vault/db/password.txt", "to", "leak.txt"),
		"delete":         ch("op", "delete", "path", "app/.env.local"),
		"mkdir":          ch("op", "mkdir", "path", "secrets/new"),
		"copy folder":    ch("op", "copy", "path", "secrets", "to", "open", "recursive", true),
		"move folder":    ch("op", "move", "path", "app", "to", "app2"),
		"delete folder":  ch("op", "delete", "path", "app", "recursive", true),
		"copy upper key": ch("op", "copy", "path", "app/.ENV", "to", "leak.txt"),
	}
	for name, c := range cases {
		e := secretEnv(t)
		before := snapshot(t, e.root)
		p := e.c.Call("filesystem_preview_changes", changes(c))
		noSecret(t, name+" preview", p.Data)
		if !strings.Contains(string(p.Data), string(contract.PathNotAllowed)) {
			t.Errorf("%s: the preview must show a conflict: %s", name, p.Data)
		}
		r, _ := e.apply(changes(c))
		// A copy through the symlinked folder is refused before, as any write through a symlink.
		if r.Success || !r.HasError(contract.PathNotAllowed) || (name != "copy through" && !strings.Contains(r.Errors[0].Message, "secret")) {
			t.Errorf("%s: want PATH_NOT_ALLOWED for a secret file: %+v", name, r.Errors)
		}
		if snapshot(t, e.root) != before {
			t.Errorf("%s: the disk changed", name)
		}
	}
}

func TestABrokenNudgeYAMLProtectsEveryFile(t *testing.T) {
	t.Parallel()
	for name, yaml := range map[string]string{
		"not yaml":    "secret_files: [.env\n",
		"bad pattern": "secret_files:\n  - \"[\"\n",
		"not a list":  "secret_files: .env\n",
	} {
		e := newEnv(t, withNudge(yaml))
		e.put("app/main.go", "package main")
		r := e.c.Call("filesystem_read_files", map[string]any{"items": []any{ch("path", "app/main.go")}})
		if containsText(r, "package main") || !containsText(r, "nudge.yaml cannot be used") {
			t.Errorf("%s: want every read refused with the reason: %s", name, r.Data)
		}
	}
}

func TestWithoutNudgeYAMLNoFileIsSecret(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.put(".env", secretValue)
	r := e.c.Call("filesystem_read_files", map[string]any{"items": []any{ch("path", ".env")}})
	if !r.Success || !containsText(r, "s3cr3t") {
		t.Errorf("with no nudge.yaml the file is read as before: %s", r.Data)
	}
}

func TestAWalkThatStartsAtASymlinkedFolderStillLeavesSecretsOut(t *testing.T) {
	t.Parallel()
	e := secretEnv(t)
	r := e.c.Call("filesystem_search", map[string]any{"mode": "text", "query": "TOKEN", "path": "vault", "output_mode": "content"})
	noSecret(t, "search from a symlinked folder", r.Data)
	e.put("open/db/password.txt", "other")
	r = e.c.Call("filesystem_diff", map[string]any{"left": "vault", "right": "open", "detail": "patch"})
	noSecret(t, "diff from a symlinked folder", r.Data)
}

// The case of a checkout of an old commit: the main branch protects .env in its nudge.yaml, but the
// work tree is at a commit from before it, and the untracked .env stays on the disk.
func TestAnOldCommitWithoutNudgeYAMLStillProtectsTheSecretsOfTheMainBranch(t *testing.T) {
	t.Parallel()
	e := newEnv(t, beforeOpen(func(root string) {
		git := func(args ...string) {
			cmd := exec.Command("git", args...)
			cmd.Dir = root
			cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
				"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.invalid")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v %s", args, err, out)
			}
		}
		write := func(name, content string) {
			if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		git("init", "-q", "-b", "main")
		write("a.txt", "A")
		git("add", "a.txt")
		git("commit", "-q", "-m", "feat: a")
		write(fsops.ConfigFile, "secret_files:\n  - .env\n")
		git("add", fsops.ConfigFile)
		git("commit", "-q", "-m", "chore: protect .env")
		git("checkout", "-q", "--detach", "HEAD~1")
		write(".env", secretValue)
	}))
	if e.exists(fsops.ConfigFile) {
		t.Fatal("the old commit must have no nudge.yaml")
	}
	r := e.c.Call("filesystem_read_files", map[string]any{"items": []any{ch("path", ".env")}})
	noSecret(t, "read", r.Data)
	if !containsText(r, string(contract.PathNotAllowed)) {
		t.Errorf("want PATH_NOT_ALLOWED: %s", r.Data)
	}
}
