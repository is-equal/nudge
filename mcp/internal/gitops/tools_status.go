package gitops

import (
	"context"
	"os"
	"strings"

	"github.com/is-equal/nudge/mcp/internal/contract"
)

type statusIn struct {
	target
	MaxFiles int `json:"max_files,omitempty" jsonschema:"most files to list per group; default 200"`
}

type headInfo struct {
	SHA     string `json:"sha"`
	Short   string `json:"short"`
	Subject string `json:"subject"`
}

func (s *service) registerStatusTools() {
	addTool(s, contract.Tool{Name: "git_get_status", Title: "Get repository status", Idempotent: true,
		Description: "Shows the branch, its upstream, how far ahead or behind it is, the HEAD commit, the operation in progress " +
			"(merge, rebase, cherry_pick, revert, bisect or none) and the staged, unstaged, untracked and conflicted files. " +
			"Use it before any change. Each file group is cut at max_files and the response says truncated; the counts are always complete."},
		s.getStatus, contract.At("max_files", contract.Range(1, 2000)))
	addTool(s, contract.Tool{Name: "git_get_signing_config", Title: "Get signing configuration", Idempotent: true,
		Description: "Shows how commits and tags are signed in this repository: the format, whether a key is configured (never the key itself), " +
			"the signing program, whether the SSH agent is set, whether 1Password seems to be the signer and whether HEAD is signed. " +
			"Use it to understand a signing failure. It never prints key material."},
		s.getSigningConfig)
}

func (r *repo) headInfo(ctx context.Context) *headInfo {
	out, err := r.try(ctx, spec{args: []string{"log", "-1", "--format=%H%x00%h%x00%s"}, readOnly: true})
	if err != nil || out.failed() {
		return nil
	}
	f := strings.SplitN(strings.TrimRight(out.stdout, "\n"), "\x00", 3)
	if len(f) != 3 {
		return nil
	}
	return &headInfo{SHA: f[0], Short: f[1], Subject: f[2]}
}

func (s *service) getStatus(ctx context.Context, _ *contract.Call, r *repo, in statusIn) contract.Result {
	max := atLeast(in.MaxFiles, 200)
	parser := newStatusParser(max)
	if _, err := r.run(ctx, spec{args: []string{"status", "--porcelain=v2", "--branch", "-z"}, readOnly: true, stdout: parser}); err != nil {
		return contract.Fail("Could not read the status", err)
	}
	st := parser.result()
	counts := st.Counts
	truncated := false
	for _, group := range []string{"staged", "unstaged", "untracked", "conflicted"} {
		truncated = truncated || counts[group] > max
	}
	cut := orEmpty[fileEntry]
	data := map[string]any{
		"repo": r.display(), "branch": st.Branch, "upstream": st.Upstream, "ahead": st.Ahead, "behind": st.Behind,
		"detached": st.Detached, "head": r.headInfo(ctx), "in_progress": r.inProgress(ctx),
		"staged": cut(st.Staged), "unstaged": cut(st.Unstaged), "untracked": cut(st.Untracked), "conflicted": cut(st.Conflicted),
		"counts": counts, "truncated": truncated,
	}
	clean := counts["staged"]+counts["unstaged"]+counts["untracked"]+counts["conflicted"] == 0
	summary := "Working tree has changes"
	if clean {
		summary = "Working tree is clean"
	}
	return contract.OK(summary, data)
}

func (r *repo) configValues(ctx context.Context) (map[string]string, *contract.Error) {
	out, err := r.read(ctx, "config", "-z", "--list")
	if err != nil {
		return nil, err
	}
	values := map[string]string{}
	for _, rec := range splitNul(out.stdout) {
		key, value, _ := strings.Cut(rec, "\n")
		values[strings.ToLower(key)] = value
	}
	return values, nil
}

func keyKind(value string) string {
	switch {
	case value == "":
		return "none"
	case strings.HasPrefix(value, "ssh-") || strings.HasPrefix(value, "key::") || strings.HasPrefix(value, "ecdsa-") || strings.HasPrefix(value, "sk-"):
		return "ssh_public_key_literal"
	case strings.Contains(value, "/") || strings.HasPrefix(value, "~") || strings.HasSuffix(value, ".pub"):
		return "ssh_key_file"
	}
	return "openpgp_key_id"
}

func (s *service) getSigningConfig(ctx context.Context, _ *contract.Call, r *repo, _ repoOnly) contract.Result {
	cfg, err := r.configValues(ctx)
	if err != nil {
		return contract.Fail("Could not read the configuration", err)
	}
	format := cfg["gpg.format"]
	if format == "" {
		format = "openpgp"
	}
	sshProgram := cfg["gpg.ssh.program"]
	sock := os.Getenv("SSH_AUTH_SOCK")
	onePassword := strings.Contains(strings.ToLower(sshProgram), "op-ssh-sign") || strings.Contains(strings.ToLower(sock), "1password")
	data := map[string]any{
		"gpg_format": format, "signing_key_configured": cfg["user.signingkey"] != "", "signing_key_type": keyKind(cfg["user.signingkey"]),
		"commit_gpgsign": cfg["commit.gpgsign"] == "true", "tag_gpgsign": cfg["tag.gpgsign"] == "true",
		"ssh_program": sshProgram, "gpg_program": firstNonEmpty(cfg["gpg.program"], cfg["gpg.openpgp.program"]),
		"allowed_signers_configured": cfg["gpg.ssh.allowedsignersfile"] != "", "ssh_auth_sock_set": sock != "",
		"uses_1password": onePassword, "head_signed": r.isSigned(ctx, "HEAD"),
	}
	return contract.OK("Signing configuration read", data)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// isSigned reports whether the commit has a signature header.
func (r *repo) isSigned(ctx context.Context, sha string) bool {
	out, err := r.try(ctx, spec{args: []string{"cat-file", "commit", sha}, readOnly: true})
	if err != nil || out.failed() {
		return false
	}
	header, _, _ := strings.Cut(out.stdout, "\n\n")
	return strings.Contains("\n"+header, "\ngpgsig ")
}
