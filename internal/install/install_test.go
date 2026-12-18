package install

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const version = "1.2.3"

var binaries = []string{"nudge", "git-mcp", "filesystem-mcp"}

func kitRoot(t *testing.T) string {
	t.Helper()
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "..", "..")
}

// release lays out a fake release folder as GitHub serves it, download/vVERSION/ASSET, with one
// small file per binary for the system and SHA256SUMS. Each file names its binary, so a test can
// tell which one was installed. corrupt names a binary whose file no longer matches its sum.
func release(t *testing.T, goos, ext string, corrupt string) string {
	t.Helper()
	dir := t.TempDir()
	assets := filepath.Join(dir, "download", "v"+version)
	if err := os.MkdirAll(assets, 0o755); err != nil {
		t.Fatal(err)
	}
	var sums strings.Builder
	for _, b := range binaries {
		name := b + "_" + version + "_" + goos + "_" + runtime.GOARCH + ext
		body := []byte("#!/bin/sh\necho " + b + " " + version + "\n")
		sum := sha256.Sum256(body)
		sums.WriteString(hex.EncodeToString(sum[:]) + "  " + name + "\n")
		if b == corrupt {
			body = append(body, '#')
		}
		if err := os.WriteFile(filepath.Join(assets, name), body, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(assets, "SHA256SUMS"), []byte(sums.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// fileURL is the file:// URL of a folder, on Windows too (file:///C:/...).
func fileURL(dir string) string {
	return "file:///" + strings.TrimPrefix(filepath.ToSlash(dir), "/")
}

func installed(t *testing.T, dir, ext string) []string {
	t.Helper()
	var names []string
	for _, b := range binaries {
		body, err := os.ReadFile(filepath.Join(dir, b+ext))
		if err != nil {
			continue
		}
		if !strings.Contains(string(body), "echo "+b+" ") {
			t.Fatalf("%s holds another binary: %q", b, body)
		}
		names = append(names, b)
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".partial") {
			t.Fatalf("a partial file is left: %s", e.Name())
		}
	}
	return names
}

func sh(t *testing.T, releases string, args ...string) (string, error) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("install.sh is for macOS and Linux")
	}
	cmd := exec.Command("sh", append([]string{filepath.Join(kitRoot(t), "install.sh")}, args...)...)
	cmd.Env = append(os.Environ(), "NUDGE_RELEASES="+fileURL(releases), "PATH=/usr/bin:/bin:/usr/sbin:/sbin")
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestTheShellScriptInstallsEveryBinaryByDefault(t *testing.T) {
	rel, dir := release(t, runtime.GOOS, "", ""), filepath.Join(t.TempDir(), "bin")
	out, err := sh(t, rel, "--version", version, "--dir", dir)
	if err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if got := installed(t, dir, ""); strings.Join(got, " ") != "nudge git-mcp filesystem-mcp" {
		t.Fatalf("installed %v", got)
	}
	info, err := os.Stat(filepath.Join(dir, "git-mcp"))
	if err != nil || info.Mode().Perm()&0o111 == 0 {
		t.Fatalf("git-mcp must be executable: %v %v", info, err)
	}
	if !strings.Contains(out, "installed nudge "+version+" in "+dir) || !strings.Contains(out, "add "+dir+" to PATH") {
		t.Fatalf("output: %s", out)
	}
}

func TestTheShellScriptInstallsOnlyTheNamedBinariesAndAcceptsAVPrefix(t *testing.T) {
	rel, dir := release(t, runtime.GOOS, "", ""), t.TempDir()
	if out, err := sh(t, rel, "--version", "v"+version, "--dir", dir, "git-mcp"); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if got := installed(t, dir, ""); strings.Join(got, " ") != "git-mcp" {
		t.Fatalf("installed %v", got)
	}
}

func TestTheShellScriptReplacesAnInstalledBinary(t *testing.T) {
	rel, dir := release(t, runtime.GOOS, "", ""), t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "nudge"), []byte("echo nudge 0.0.1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := sh(t, rel, "--version", version, "--dir", dir, "nudge"); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if body, _ := os.ReadFile(filepath.Join(dir, "nudge")); !strings.Contains(string(body), version) {
		t.Fatalf("nudge was not updated: %q", body)
	}
}

func TestTheShellScriptInstallsNothingWhenOneBinaryDoesNotMatchItsSum(t *testing.T) {
	rel, dir := release(t, runtime.GOOS, "", "filesystem-mcp"), t.TempDir()
	out, err := sh(t, rel, "--version", version, "--dir", dir)
	if err == nil || !strings.Contains(out, "does not match the release SHA256SUMS") {
		t.Fatalf("want a refusal, got %v %s", err, out)
	}
	if got := installed(t, dir, ""); len(got) != 0 {
		t.Fatalf("installed %v", got)
	}
}

func TestTheShellScriptRefusesBadInput(t *testing.T) {
	rel := release(t, runtime.GOOS, "", "")
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--version", version, "other-mcp"}, "unknown argument: other-mcp"},
		{[]string{"--version", "1.2.3;rm"}, "not a version"},
		{[]string{"--version", "9.9.9"}, "could not download"},
		{[]string{"--version"}, "--version needs a value"},
	} {
		out, err := sh(t, rel, append([]string{"--dir", t.TempDir()}, tc.args...)...)
		if err == nil || !strings.Contains(out, tc.want) {
			t.Errorf("%v: want %q, got %v %s", tc.args, tc.want, err, out)
		}
	}
}

func pwsh(t *testing.T, script string, env ...string) (string, error) {
	t.Helper()
	bin, err := exec.LookPath("pwsh")
	if err != nil {
		t.Skip("pwsh is not installed")
	}
	// The error view of pwsh adds colors and wraps the message to the terminal width, so the test
	// prints the message of the error itself.
	wrapped := "try { " + script + " } catch { [Console]::Error.WriteLine($_.Exception.Message); exit 1 }"
	cmd := exec.Command(bin, "-NoProfile", "-NonInteractive", "-Command", wrapped)
	cmd.Dir = kitRoot(t)
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestThePowerShellScriptInstallsEveryBinaryByDefault(t *testing.T) {
	rel, dir := release(t, "windows", ".exe", ""), filepath.Join(t.TempDir(), "bin")
	out, err := pwsh(t, "./install.ps1 -Version "+version+" -Dir '"+dir+"'", "NUDGE_RELEASES="+fileURL(rel))
	if err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if got := installed(t, dir, ".exe"); strings.Join(got, " ") != "nudge git-mcp filesystem-mcp" {
		t.Fatalf("installed %v", got)
	}
	if !strings.Contains(out, "installed git-mcp "+version) || !strings.Contains(out, "add "+dir+" to PATH") {
		t.Fatalf("output: %s", out)
	}
}

// irm | iex runs the script with no arguments, so the options come from the environment.
func TestThePowerShellScriptTakesItsOptionsFromTheEnvironmentUnderIex(t *testing.T) {
	rel, dir := release(t, "windows", ".exe", ""), t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "git-mcp.exe"), []byte("echo git-mcp 0.0.1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	out, err := pwsh(t, "Get-Content -Raw ./install.ps1 | Invoke-Expression",
		"NUDGE_RELEASES="+fileURL(rel), "NUDGE_VERSION=v"+version, "NUDGE_DIR="+dir, "NUDGE_SERVERS=git-mcp, nudge")
	if err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if got := installed(t, dir, ".exe"); strings.Join(got, " ") != "nudge git-mcp" {
		t.Fatalf("installed %v", got)
	}
	if body, _ := os.ReadFile(filepath.Join(dir, "git-mcp.exe")); !strings.Contains(string(body), version) {
		t.Fatalf("git-mcp was not updated: %q", body)
	}
}

func TestThePowerShellScriptInstallsNothingWhenOneBinaryDoesNotMatchItsSum(t *testing.T) {
	rel, dir := release(t, "windows", ".exe", "nudge"), t.TempDir()
	out, err := pwsh(t, "./install.ps1 -Version "+version+" -Dir '"+dir+"'", "NUDGE_RELEASES="+fileURL(rel))
	if err == nil || !strings.Contains(out, "does not match the release SHA256SUMS") {
		t.Fatalf("want a refusal, got %v %s", err, out)
	}
	if got := installed(t, dir, ".exe"); len(got) != 0 {
		t.Fatalf("installed %v", got)
	}
}

func TestThePowerShellScriptRefusesBadInput(t *testing.T) {
	rel := release(t, "windows", ".exe", "")
	for _, tc := range []struct {
		args, want string
	}{
		{"-Version " + version + " other-mcp", "unknown argument: other-mcp"},
		{"-Version '1.2.3;rm'", "not a version"},
		{"-Version 9.9.9", "could not download"},
	} {
		out, err := pwsh(t, "./install.ps1 "+tc.args+" -Dir '"+t.TempDir()+"'", "NUDGE_RELEASES="+fileURL(rel))
		if err == nil || !strings.Contains(out, tc.want) {
			t.Errorf("%s: want %q, got %v %s", tc.args, tc.want, err, out)
		}
	}
}
