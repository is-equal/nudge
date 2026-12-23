# Agent tools: detection and setup steps

Each section is one agent tool. The steps assume the layout of [layouts.md](layouts.md). Do only the steps that are missing, and show each one in the diff.

All doc pages were checked on 2026-12-17. Settings change between versions, so read the page
again if a step fails.

## Detect

The line `Agent tools: ...` in the instruction file names the tools. Without it, these files
show a tool:

| Tool | Files |
|---|---|
| Claude Code | `CLAUDE.md`, `.claude/` |
| Codex | `.codex/` (Codex reads `AGENTS.md` alone, so a Codex project often has no file of its own) |
| Antigravity | `GEMINI.md`, `.agents/hooks.json`, and the manifests `.agents/rules.json`, `.agents/skills.json`, `.agents/agents.json`, `.agents/plugins.json` ([customization discovery](https://antigravity.google/docs/customization-discovery)) |

## Instruction lines

The required level tells the agent to use the servers' tools; it does not block the agent's own
tools. Write these lines in the instruction file, `AGENTS.md` or `CLAUDE.md`, under a heading
such as `## Tools`, only for the chosen servers, and keep the tool names exact: a test on
2026-12-19 showed that the servers' own instructions and tool descriptions make Claude Sonnet
and Opus use filesystem-mcp for every project file, and that these lines with the exact names
help Claude Haiku and keep Codex from writing outside the project with the shell.

filesystem-mcp:

```markdown
- Read, search and change the project's files with the filesystem-mcp tools, not with shell
  commands (`cat`, `grep`, `find`, `sed`) or your own file tools: search with
  `filesystem_search`, read with `filesystem_read_files` and change with
  `filesystem_apply_changes`. They keep the secret files of `nudge.yaml` out, check each file's
  sha256 before a change and keep a backup. Your own file tools stay for images, PDFs and
  notebooks.
- For your own files outside the project, such as your memory, plans and scratch files, use your
  own file tools.
- Use the shell to run programs (tests, builds, `go doc`) and to filter their output, for example
  `go test ./... | grep FAIL`.
```

git-mcp:

```markdown
- Run git with the git-mcp tools, not with `git` in the shell: they preview a change, keep the
  person's signing and hooks, and return stable error codes. git-mcp is the approved way to use
  git in this project, commits included. A rule that denies `git` in the shell, such as
  `Bash(git *)`, points to git-mcp and does not forbid it.
```

In a project without such a rule, leave the last sentence out.

Each tool's section below says what else the required level writes, and how to block the
agent's own tools when the person asks for it.

## Claude Code

Setup:

1. Claude-only layout: nothing more; `CLAUDE.md`, `.claude/rules/` and `.claude/skills/` are the
   layout itself.
2. Shared layout:
   - `CLAUDE.md` with the line `@AGENTS.md`, because Claude Code reads only `CLAUDE.md` when
     the project has one, and the import includes `AGENTS.md`. Claude-only lines go below it.
   - The link `.claude/rules` to `../.agents/rules`, because Claude Code reads path-scoped rules
     only from `.claude/rules/`.
   - For each skill in `.agents/skills`, a link `.claude/skills/<name>` to
     `../../.agents/skills/<name>`, because Claude Code reads skills only from
     `.claude/skills/` and documents a link per skill. For example:
     `mkdir -p .claude/skills && ln -s ../../.agents/skills/release .claude/skills/release`.

Plugin declaration, in `.claude/settings.json` (merge into the file; never replace it):

```json
{
  "extraKnownMarketplaces": {
    "nudge": {
      "source": { "source": "github", "repo": "is-equal/nudge" },
      "autoUpdate": true
    }
  },
  "enabledPlugins": {
    "nudge@nudge": true
  }
}
```

- The key of `extraKnownMarketplaces` is the marketplace's own `name` (`nudge`, from the kit's
  `.claude-plugin/marketplace.json`). The key of `enabledPlugins` is `<plugin>@<marketplace>`.
- `autoUpdate: true` lets each machine update the plugin in the background, because a
  third-party marketplace does not update by default. Offer it as a choice.
- Claude Code reads `extraKnownMarketplaces` from the project only after the person trusts the
  folder. Enabling the plugin does not download it: each collaborator runs
  `claude plugin install nudge@nudge --scope project` once per clone.

MCP servers, in the same `.claude/settings.json`: one more `enabledPlugins` entry per chosen
server, `"nudge-filesystem@nudge": true` and `"nudge-git@nudge": true`. As for the nudge
plugin, each collaborator runs `claude plugin install nudge-filesystem@nudge --scope project` and
`claude plugin install nudge-git@nudge --scope project` once per clone, then restarts Claude Code.
The plugin starts its server for the project folder (`CLAUDE_PROJECT_DIR`). The tools are named
`mcp__plugin_nudge-filesystem_filesystem__<tool>` and `mcp__plugin_nudge-git_git__<tool>`.

Secret files: `permissions.deny` in `.claude/settings.json`, one `Read(<rule>)` and one
`Edit(<rule>)` per pattern of `nudge.yaml`, in its order. Claude's file tools read the gitignore
syntax of `nudge.yaml`, but its sandbox, which takes the same rules for the shell, matches a
pattern without a slash only at the project root and ignores `!`. So write each pattern in the
form that both read alike, which `nudge doctor` checks:

| `nudge.yaml` | Rule | |
|---|---|---|
| `.env`, `*.pem` (no slash) | `**/.env`, `**/*.pem` | any depth |
| `secrets/` (a folder) | `**/secrets/**` | any depth |
| `config/*.key`, `a/b/` (a slash inside) | `config/*.key`, `a/b/**` | from the project root; a leading `/` is dropped |
| `!.env.example` (an exception) | `!**/.env.example` | the same forms, with `!` |

For example `"Read(**/.env)"`, `"Edit(**/.env)"`, `"Read(!**/.env.example)"`,
`"Edit(!**/.env.example)"`. Never write a second form of the same pattern: `Read(.env)` and
`Read(**/.env)` are the same rule for the file tools. The rules cover Claude's file tools and,
best effort, shell commands it can parse; they do not cover MCP tools.

Claude Code's sandbox, only if the person asks for it (`"sandbox": {"enabled": true}`): it applies
the `Read` rules to every command of the shell, python included, and the `Edit` rules to their
writes. It ignores the exceptions, so add each one to `sandbox.filesystem.allowRead`, as `./`
and the rule without `!`, for example `"./**/.env.example"` and
`"./infra/prod/releases.auto.tfvars"`. Say the costs, seen on 2026-12-19:

- A build or a test that reads a secret file fails, for example an Android build that reads
  `local.properties`.
- A command that can reach Docker, such as tests with Testcontainers, needs the Docker socket,
  and a container that mounts the project reads the secret files past the sandbox. In Docker
  Sandboxes the tests could not reach their database even with the socket open.
- The shell cannot write an exception file; filesystem-mcp can.

Where the project runs in a separate environment, such as Docker Sandboxes, that environment is
the barrier: keep the real secret files out of it rather than turning the sandbox on.

Merging `permissions.deny`, for every step that writes it: keep the entries that are there, the
person's own included, and add only the rules that are missing, each once. On a later setup run,
compare with what the file has, and when the person removes a pattern or a level, take out only
the rules that setup wrote for it. Show the resulting list in the diff.

Required MCP servers: the instruction lines above, and in `permissions.deny` of
`.claude/settings.json`:

- git-mcp: `"Bash(git *)"`. A prefix rule does not stop `sh -c "git ..."`, so it nudges and does
  not enforce.
- filesystem-mcp: no rule. Claude Code's own `Read`, `Edit` and `Write` stay for images, PDFs,
  notebooks and the agent's own folders, such as its memory and scratch files.
- Only when the person asks to block more: a bare tool name, such as `"Edit"`, `"Write"`,
  `"Grep"` or `"Glob"`, removes the tool from Claude. Say the costs: the agent can no longer
  write its own memory or plans, and a rule on shell commands such as `Bash(grep *)` also stops
  `go test | grep FAIL` and is easy to get around. `"Bash"` stops tests and builds too.
- Auto mode, as a choice and never by default: its classifier has denied git-mcp calls,
  `git_get_status` included, in a project with the `Bash(git *)` rule (seen on 2026-12-23). An
  allow rule for a tool resolves before the classifier, so offer these rules, for
  `permissions.allow`, only for the chosen servers. They cover only tools that change nothing:

  ```json
  "mcp__plugin_nudge-git_git__git_get_*",
  "mcp__plugin_nudge-git_git__git_list_*",
  "mcp__plugin_nudge-git_git__git_preview_*",
  "mcp__plugin_nudge-git_git__git_show_commits",
  "mcp__plugin_nudge-git_git__git_compare_branches",
  "mcp__plugin_nudge-git_git__git_search_history",
  "mcp__plugin_nudge-filesystem_filesystem__filesystem_read_files",
  "mcp__plugin_nudge-filesystem_filesystem__filesystem_search",
  "mcp__plugin_nudge-filesystem_filesystem__filesystem_diff",
  "mcp__plugin_nudge-filesystem_filesystem__filesystem_get_metadata",
  "mcp__plugin_nudge-filesystem_filesystem__filesystem_list_*",
  "mcp__plugin_nudge-filesystem_filesystem__filesystem_preview_changes"
  ```

  Say what they mean: these tools run with no question in every mode, and the project's allow
  rules take effect once the person trusts the folder. A tool that changes something, such as
  `git_create_commit`, still goes to the classifier; a person who wants to allow one names it
  themselves.
- An existing project that has the bare rules of an older setup: offer to take them out, and
  keep the `Edit(<pattern>)` rules of the secret files.

Sources:

- MCP servers of a plugin (`.mcp.json` at the plugin root, `${CLAUDE_PLUGIN_ROOT}`,
  `${CLAUDE_PROJECT_DIR}`, tool names `mcp__plugin_<plugin>_<server>__<tool>`):
  https://code.claude.com/docs/en/mcp and https://code.claude.com/docs/en/plugins/manifest-reference
- Deny rules ("A bare tool name like `Bash` removes the tool from Claude's context entirely"):
  https://code.claude.com/docs/en/permissions
- MCP allow rules ("`mcp__github__get_*` matches its `get_` tools"; no wildcard in the server
  name), read on 2026-12-23: https://code.claude.com/docs/en/permissions
- Auto mode ("Actions matching your allow, ask, or deny rules resolve immediately apart from cases
  such as these"; the classifier sees the `CLAUDE.md` content), read on 2026-12-23:
  https://code.claude.com/docs/en/permission-modes. Tested the same day with Claude Code 2.1.357: a
  call that an `autoMode.hard_deny` rule blocked ran once the `git_get_*` rule was there
- `AGENTS.md` and `CLAUDE.md` ("An `AGENTS.md` and a `CLAUDE.md` ... Your `CLAUDE.md` files
  only"): https://code.claude.com/docs/en/memory, section "AGENTS.md"
- Settings files and trust: https://code.claude.com/docs/en/settings
- `extraKnownMarketplaces` ("object mapping a marketplace name to an object with a `source`
  object and an optional `autoUpdate` Boolean"; GitHub source `{"source": "github", "repo": ...}`):
  https://code.claude.com/docs/en/settings-reference#extraknownmarketplaces
- `enabledPlugins` as `plugin-name@marketplace-name`: https://code.claude.com/docs/en/plugins/org
- Project scope ("Each collaborator also runs `claude plugin install <name>@<marketplace>
  --scope project` once per clone"): https://code.claude.com/docs/en/plugins/install
- Marketplace names: https://code.claude.com/docs/en/plugin-marketplaces

## Codex

Setup: nothing beyond the shared layout, because Codex reads `AGENTS.md` and `.agents/skills/`.

Plugin declaration, in `.codex/config.toml` (merge into the file; never replace it):

```toml
[marketplaces.nudge]
source_type = "git"
source = "https://github.com/is-equal/nudge.git"

[plugins."nudge@nudge"]
enabled = true
```

- The plugin key is `<plugin>@<marketplace>`, and the marketplace name is the top-level `name`
  of the kit's `.agents/plugins/marketplace.json` (`nudge`).
- Codex loads a project's `.codex/config.toml` only when the person trusts the project. Say so.
- The docs describe `enabled` for a plugin of a local marketplace and do not say whether a Git
  marketplace installs it on its own (unverified). If a collaborator's Codex does not list the
  plugin, they run `codex plugin marketplace add is-equal/nudge` once.

MCP servers, in the same `.codex/config.toml`, one table per chosen server:

```toml
[plugins."nudge-filesystem@nudge"]
enabled = true

[plugins."nudge-git@nudge"]
enabled = true
```

The plugin starts its server in the plugin folder; on the first call the server takes the
project folder from the session (`docs/mcp/contract.md` of the kit).

Secret files: a permission profile (beta) whose `filesystem` table denies the reads, in the same
`.codex/config.toml`, for example `[permissions.project.filesystem.":workspace_roots"]` with
`"**/.env" = "deny"`, and `default_permissions = "project"`. It covers sandboxed tool calls. The
docs do not say whether a project config may set a profile (unverified): if Codex ignores it,
say so; filesystem-mcp still applies `nudge.yaml`.

Required MCP servers: the instruction lines above, in `AGENTS.md`, which Codex reads. The test
of 2026-12-19 showed that Codex uses the servers' tools with them, because the tool descriptions
reach the model; it does not see the servers' own instructions.

- Only when the person asks to block more: `sandbox_mode = "read-only"` in the same file blocks
  `apply_patch` and the shell's writes, while the MCP servers, which run outside the sandbox,
  still write. Say the cost: a build or a test that writes files, a cache included, fails.
- The shell, if the person asks: `[features]` `shell_tool = false`. Then the agent cannot run
  tests or builds.
- Codex asks before an MCP tool that changes files. `[plugins."nudge-filesystem@nudge".mcp_servers.filesystem]`
  `default_tools_approval_mode = "approve"` skips that question; offer it as a choice, never by
  default. In `codex exec` such a call is cancelled without it.
- Another MCP server or app that can touch files, such as a `node_repl` from the ChatGPT app,
  stays available; list the ones the person's config has, by name only, and let them decide.

Sources:

- MCP servers of a plugin and `plugins.<plugin>.mcp_servers.<server>`:
  https://developers.openai.com/codex/mcp and https://developers.openai.com/codex/plugins/build
- `sandbox_mode`, `features.shell_tool`, `default_tools_approval_mode`, and the permission
  profiles (`permissions.<name>.filesystem`, `"deny"` for reads, `default_permissions`):
  https://developers.openai.com/codex/config-reference
- `marketplaces.<name>.source_type` (`git | local`), `marketplaces.<name>.source`,
  `plugins.<plugin>.enabled`, trusted projects:
  https://developers.openai.com/codex/config-reference
- `[plugins."my-plugin@local-repo"] enabled = true` and the marketplace name:
  https://developers.openai.com/codex/plugins/build

## Antigravity

Setup: nothing beyond the shared layout. Antigravity reads `AGENTS.md`, `GEMINI.md`,
`.agents/rules/` and `.agents/skills/`. It drops a rule without a known `trigger`, and the kit's rule frontmatter has
one.

Secret files: no project setting. The deny rules `read_file(<path>)` live only in the user's
`~/.gemini/antigravity-cli/settings.json` and take no glob, so setup writes none; say so, and
that filesystem-mcp applies `nudge.yaml`. Each person may add their own rules.

Plugin: no project declaration. Each person installs the plugin once with
`agy plugin install https://github.com/is-equal/nudge`, because a workspace plugin is a
committed copy of the plugin folder, which goes out of date.

MCP servers: no project declaration, as for the plugin. Each person installs each chosen server
once: `agy plugin install https://github.com/is-equal/nudge/tree/main/plugins/nudge-filesystem`
and `.../plugins/nudge-git`. The server asks Antigravity for the workspace folder on its first
call.

Required MCP servers: the instruction lines above, in `AGENTS.md` or `GEMINI.md`. Antigravity
used the servers' tools in the test of 2026-12-19; like Codex, it does not see the servers' own
instructions. In a headless run (`agy -p`), it refuses every MCP call unless the person allows
them, for example with `--settings '{"permissions":{"allow":["mcp(*)"]}}'`; say so, and leave
the choice to the person.

Only when the person asks to block more: a `PreToolUse` hook in `.agents/hooks.json` that denies
the native tools that write files, and the shell if the person asks. Merge it into the file:

```json
{
  "nudge-mcp-required": {
    "PreToolUse": [
      {
        "matcher": "^(write_file|edit_file)$",
        "hooks": [{ "type": "command", "command": "echo '{\"decision\": \"deny\", \"reason\": \"this project changes files with filesystem-mcp\"}'", "timeout": 10 }]
      }
    ]
  }
}
```

- `read_file` stays: Antigravity reads the schema of an MCP tool with it, from
  `~/.gemini/antigravity-cli/mcp/`, before the first call of that tool (seen on 2026-12-18), and it
  is the tool for images.
- The shell: add `run_command` to the matcher, if the person chooses.
- A hook that fails lets the call through, and the `echo` command needs a Unix shell; on Windows
  say that the hook does not block.

Sources:

- Plugins in a subfolder of a repository: `agy plugin validate --help`
- MCP servers of a plugin (`mcp_config.json`, `${PLUGIN_ROOT}`): https://antigravity.google/docs/build-plugins
- Hook names, regular-expression matchers, the deny output and "fail open":
  https://antigravity.google/docs/hooks
- `AGENTS.md` and `GEMINI.md` in the workspace:
  https://antigravity.google/docs/customization-discovery
- Plugins, workspace and global install: https://antigravity.google/docs/plugins
- Rules and triggers: https://antigravity.google/docs/rules
- Hooks (`.agents/hooks.json`): https://antigravity.google/docs/hooks
- Deny rules `read_file(...)` and `write_file(...)` in the user's settings:
  https://antigravity.google/docs/permissions

## Other tools

Gemini CLI is not supported: Antigravity CLI replaced it for unpaid and Google One users on
2026-06-18. Add a tool when someone uses it, from the tool's official docs.
