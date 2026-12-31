// Package gitops implements the tools of git-mcp. Every tool runs the native git binary with
// separate arguments, so the person's own git configuration, hooks, signing and credential
// helpers apply exactly as in a terminal.
package gitops

import (
	"context"
	"time"

	"github.com/is-equal/nudge/internal/contract"
)

// Options sets the time limits of the tools that may wait for a person or a network.
type Options struct {
	// NetworkTimeout bounds fetch, pull and push. The default is 5 minutes.
	NetworkTimeout time.Duration
	// WriteTimeout bounds the commands that may wait for a signing approval or run hooks. The
	// default is 3 minutes.
	WriteTimeout time.Duration
	// BackupKeep is the number of newest backups of a repository that stay. The default is 20.
	BackupKeep int
	// BackupMaxAge removes a backup older than this. The default is 24 hours.
	BackupMaxAge time.Duration
	// BackupMaxBytes removes the oldest backups while those of a repository total more than
	// this. The default is 100 MiB.
	BackupMaxBytes int64
}

const (
	hooksNote   = "Hooks and the repository's own git configuration run project code here, as git does in a terminal; this server keeps that behavior."
	windowsNote = "On Windows a cancelled call stops git but may leave its child processes (ssh, gpg, hooks) running until they end."
)

// hookTools run hooks, so the note applies.
var hookTools = map[string]bool{"git_create_commit": true, "git_amend_commit": true, "git_execute_merge": true, "git_execute_rebase": true,
	"git_cherry_pick": true, "git_revert": true, "git_pull": true, "git_continue_operation": true}

type service struct {
	srv  *contract.Server
	opts Options
}

// Register adds the git tools to the server. The read profile of the contract keeps only the
// read-only ones.
func Register(s *contract.Server, opts Options) error {
	if opts.NetworkTimeout <= 0 {
		opts.NetworkTimeout = 5 * time.Minute
	}
	if opts.WriteTimeout <= 0 {
		opts.WriteTimeout = 3 * time.Minute
	}
	if opts.BackupKeep <= 0 {
		opts.BackupKeep = 20
	}
	if opts.BackupMaxAge <= 0 {
		opts.BackupMaxAge = 24 * time.Hour
	}
	if opts.BackupMaxBytes <= 0 {
		opts.BackupMaxBytes = 100 << 20
	}
	svc := &service{srv: s, opts: opts}
	if s.Cfg.Profile != "read" {
		svc.pruneOldBackups()
	}
	svc.registerStatusTools()
	svc.registerHistoryTools()
	svc.registerBranchTools()
	svc.registerCommitTools()
	svc.registerRemoteTools()
	svc.registerMergeTools()
	svc.registerStashTagTools()
	svc.registerWorktreeTools()
	svc.registerConflictTools()
	svc.registerRecoveryTools()
	svc.registerRestoreTools()
	return nil
}

// target is embedded in every tool input.
type target struct {
	Repo string `json:"repo,omitempty" jsonschema:"path of the repository, absolute or relative to the root; optional when the server has exactly one root"`
}

func (t target) repoArg() string { return t.Repo }

type hasRepo interface{ repoArg() string }

// addTool registers a tool whose handler receives the resolved repository.
func addTool[In hasRepo](s *service, t contract.Tool, h func(ctx context.Context, c *contract.Call, r *repo, in In) contract.Result, rules ...contract.Rule) {
	if hookTools[t.Name] {
		t.Description += " " + hooksNote
	}
	if t.Network || hookTools[t.Name] {
		t.Description += " " + windowsNote
	}
	switch {
	case t.Network:
		t.Timeout = s.opts.NetworkTimeout
	case t.Effect != contract.ReadOnly:
		t.Timeout = s.opts.WriteTimeout
	}
	contract.Add(s.srv, t, contract.Schema[In](rules...), func(ctx context.Context, c *contract.Call, in In) contract.Result {
		r, err := s.openRepo(ctx, in.repoArg())
		if err != nil {
			return contract.Fail("Repository not available", err)
		}
		if t.Effect != contract.ReadOnly {
			release, err := s.lockRepo(ctx, r)
			if err != nil {
				return contract.Fail("Repository busy", err)
			}
			defer release()
		}
		return h(ctx, c, r, in)
	})
}

func atLeast(n, def int) int {
	if n <= 0 {
		return def
	}
	return n
}
