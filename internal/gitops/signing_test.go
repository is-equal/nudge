package gitops_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/is-equal/nudge/internal/contract"
)

func sshKey(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("ssh-keygen"); err != nil {
		t.Skip("ssh-keygen is not installed")
	}
	key := filepath.Join(t.TempDir(), "k")
	git(t, filepath.Dir(key), "version")
	if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", key).CombinedOutput(); err != nil {
		t.Skipf("ssh-keygen failed: %v %s", err, out)
	}
	return key
}

func stagedRepo(t *testing.T) string {
	t.Helper()
	dir := seededRepo(t)
	write(t, dir, "x.txt", "x")
	git(t, dir, "add", "x.txt")
	return dir
}

func TestACommitIsSignedWithTheSshKeyOfTheRepositoryConfiguration(t *testing.T) {
	t.Parallel()
	key := sshKey(t)
	dir := stagedRepo(t)
	git(t, dir, "config", "gpg.format", "ssh")
	git(t, dir, "config", "user.signingkey", key+".pub")
	git(t, dir, "config", "commit.gpgsign", "true")
	c := connect(t, dir)
	r := ok(t, c, "git_create_commit", args{"message": "feat: signed"})
	if !field[bool](t, r, "signed") || !strings.Contains(git(t, dir, "cat-file", "-p", "HEAD"), "gpgsig") {
		t.Fatalf("the commit must carry a signature: %s", r.Data)
	}
	// git has no allowed signers file here, so it cannot check the signature that it made.
	if status := field[string](t, r, "signature_status"); status != "cannot_check" {
		t.Fatalf("a signature that git cannot check is cannot_check, not %q", status)
	}
	var cfg struct {
		Format     string `json:"gpg_format"`
		KeyKind    string `json:"signing_key_type"`
		Configured bool   `json:"signing_key_configured"`
		CommitSign bool   `json:"commit_gpgsign"`
		HeadSigned bool   `json:"head_signed"`
	}
	ok(t, c, "git_get_signing_config", args{}).DataInto(t, &cfg)
	if cfg.Format != "ssh" || !cfg.Configured || cfg.KeyKind != "ssh_key_file" || !cfg.CommitSign || !cfg.HeadSigned {
		t.Fatalf("unexpected signing config: %+v", cfg)
	}
}

func TestSigningConfigNeverShowsTheKey(t *testing.T) {
	t.Parallel()
	dir := seededRepo(t)
	git(t, dir, "config", "user.signingkey", "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5SECRETKEYMATERIAL")
	r := ok(t, connect(t, dir), "git_get_signing_config", args{})
	if strings.Contains(string(r.Data), "SECRETKEYMATERIAL") {
		t.Fatalf("the key must not appear: %s", r.Data)
	}
}

func TestAFailingSigningProgramGivesARetryableSignatureError(t *testing.T) {
	t.Parallel()
	key := sshKey(t)
	dir := stagedRepo(t)
	program := filepath.Join(t.TempDir(), "fake-sign")
	if err := os.WriteFile(program, []byte("#!/bin/sh\necho 'agent refused operation' >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "config", "gpg.format", "ssh")
	git(t, dir, "config", "user.signingkey", key+".pub")
	git(t, dir, "config", "gpg.ssh.program", program)
	git(t, dir, "config", "commit.gpgsign", "true")
	head := git(t, dir, "rev-parse", "HEAD")
	r := connect(t, dir).Call("git_create_commit", args{"message": "feat: x"})
	wantCode(t, r, contract.SignatureAuthorizationRequired)
	if !r.Errors[0].Retryable || !r.Errors[0].UserAction || git(t, dir, "rev-parse", "HEAD") != head {
		t.Fatalf("want a retryable error that asks the person, and no commit: %+v", r.Errors)
	}
}

func TestASigningProgramThatFailsSilentlyIsStillASignatureError(t *testing.T) {
	t.Parallel()
	key := sshKey(t)
	dir := stagedRepo(t)
	program := filepath.Join(t.TempDir(), "silent-sign")
	if err := os.WriteFile(program, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{"gpg.format": "ssh", "user.signingkey": key + ".pub", "gpg.ssh.program": program, "commit.gpgsign": "true"} {
		git(t, dir, "config", k, v)
	}
	wantCode(t, connect(t, dir).Call("git_create_commit", args{"message": "feat: x"}), contract.SignatureAuthorizationRequired)
}
