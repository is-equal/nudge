package fsops_test

import (
	"os"
	"path/filepath"
	"testing"
)

// TestMain isolates the whole test process once: the git that a search runs reads only this
// configuration, never the person's own config, SSH agent or home. The environment is set once, not
// per test, so the tests can run in parallel.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "fsops-home-")
	if err != nil {
		panic(err)
	}
	global := filepath.Join(home, "gitconfig")
	if err := os.WriteFile(global, []byte("[init]\n\tdefaultBranch = main\n[user]\n\tname = Test User\n\temail = test@example.com\n[commit]\n\tgpgsign = false\n"), 0o644); err != nil {
		panic(err)
	}
	for k, v := range map[string]string{"HOME": home, "XDG_CONFIG_HOME": filepath.Join(home, "xdg"), "GIT_CONFIG_GLOBAL": global,
		"GIT_CONFIG_NOSYSTEM": "1", "SSH_AUTH_SOCK": ""} {
		os.Setenv(k, v)
	}
	for _, v := range []string{"GIT_DIR", "GIT_INDEX_FILE", "GIT_WORK_TREE", "GIT_CONFIG_COUNT"} {
		os.Unsetenv(v)
	}
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}
