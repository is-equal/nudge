# nudge

A small kit of plain instructions for AI coding agents: generic rules, a few skills, three
specialist agents and an `AGENTS.md` template. It nudges a project toward good practice without boxing the agent in, and it
works with any agent that reads `AGENTS.md` and Agent Skills.

## Principles

- Plain Markdown, short and clear. No tool tricks, so it keeps working with new models and tools.
- The kit holds the method; each project holds its own facts.
- A generic skill finds out how the project works and follows it. It never imposes a layout.
- Nothing changes a global or machine setting. Every change to a project is shown before it is written.

## Install

| Tool | From GitHub | From a local clone |
|---|---|---|
| Claude Code | `/plugin marketplace add is-equal/nudge`, then `/plugin install nudge@nudge` | a local directory marketplace, in a project |
| OpenAI Codex | `codex plugin marketplace add is-equal/nudge`, then `codex plugin add nudge@nudge` | a local marketplace |
| Antigravity | `agy plugin install https://github.com/is-equal/nudge` | `agy plugin install <path of the clone>` |

Codex needs the Agent Plugins schema 1.0.0. Other agent tools get support when someone uses
them, from each tool's official docs.

The plugin carries only the skills and the agents. The rules and the `AGENTS.md` template are copied into each
project, because Claude Code and Codex plugins cannot carry rules, and a rule in the project
also reaches CI, reviewers and people without the plugin. The setup skill can declare the plugin
in the project's Claude Code and Codex settings, so each collaborator is offered it.

## Use

| Skill | When |
|---|---|
| setup (`/nudge:setup` in Claude Code) | A project without nudge, or to add or remove an agent tool. It reads the project, asks which agent tools it supports and only what it could not find, shows the diff and writes after your OK. It also offers the MCP servers. |
| update (`/nudge:update`) | After the plugin updates, or when the doctor reports drift from the kit. |
| doctor (`/nudge:doctor`) | To check the agent files, for example before a commit that changes them. |
| explain (`/nudge:explain`) | To understand or explain a plan, a concept, the project or a change: diagram first, macro to micro, every fact checked against the code. The result goes where you want it (an answer, an artifact, a page, slides, or the project's docs in their own format); saving it is your choice. It also checks docs links and diagrams, and restructures pages. |

The plugin also has three specialist agents. Each one answers questions, reviews or changes, in its own
context, and follows the docs of the project:

| Agent | What it knows |
|---|---|
| website-designer (`nudge:website-designer` in Claude Code) | The message, the design, the texts and the accessibility of a website |
| website-seo (`nudge:website-seo`) | How people, search engines and AI models find a website |
| brand-designer (`nudge:brand-designer`) | Logos, symbols, icons, colors and typography |

Claude Code and Antigravity load them from `agents/`
([Claude Code](https://code.claude.com/docs/en/plugins-reference),
[Antigravity](https://antigravity.google/docs/build-plugins)); they are tested in Claude Code only. A Codex
plugin has no place for agents ([Codex](https://developers.openai.com/codex/plugins/build)).

The skills run the `nudge` CLI for their deterministic part (see Install). The doctor also runs
alone, for example in CI: `nudge doctor ai PATH [--changed] --kit KIT` (exit code 1 on an error),
where KIT is the kit root (a clone, or the plugin folder). Without `--kit` and `NUDGE_KIT`, the
doctor and `nudge sync` use the nudge plugin that Claude Code installed, and say which.

## Layouts and agent tools

Setup asks which agent tools the project supports and records them in the instruction file, in
the line `Agent tools: ...`. A project that uses only Claude Code keeps everything in
`CLAUDE.md`, `.claude/rules/` and `.claude/skills/`. Any other tool, or more than one, uses
`AGENTS.md`, `.agents/rules/` and `.agents/skills/`, with links for Claude Code. Setup moves the
files when a tool is added or removed (`skills/setup/references/layouts.md`). The doctor checks
only the files of the project's tools.

## Update a project

1. Update the plugin (Claude Code does it in the background when the marketplace has
   auto-update on).
2. Run the update skill in the project. It shows the diff of the kit blocks and the generic
   rules, explains the changes and writes them after your OK. The CLI also runs alone:
   `nudge sync [--check | --apply] [PATH] --kit KIT` (`--check` exits with 1 when a copy differs
   from the kit).

The doctor has only the `ai` layer now (agent files). The `docs`, `code` and `tests` layers come
later; the explain skill checks docs links and diagrams.

## Explain

The explain skill helps people understand a plan, a concept, the current project or a change,
with one method for every medium: diagram first, macro to micro, short text,
sources cited, and each fact checked against the code before it is written. It finds the
project's conventions and follows them, and shapes the content with public models: Diátaxis for
what the reader needs, the C4 model for the level and the diagrams, and arc42 for the questions
that help to understand a system (`skills/explain/references/models.md`). The models never set
the format: the result goes where the person wants it, and keeping it in the project's docs is
their choice. The skill creates no template in the project. `nudge explain` checks links, SVG
diagrams and splits. They keep no config file: the project's values are flags, and the agent judges each
broken reference that the link check lists.

## Install

The skills need the `nudge` CLI, and the MCP plugins need their server: three Go binaries,
`nudge`, `git-mcp` and `filesystem-mcp`, with no runtime to install. The install scripts download
the archive for your system from the GitHub release, check it against its `SHA256SUMS` and put the
binaries in a folder of yours. They change no PATH and no shell profile; when the folder is not on
PATH, they say how to add it. Download the script, read it, then run the file: the kit's own rules
never pipe a downloaded script into a shell, because what runs is then never seen.

macOS and Linux, into `~/.local/bin` (`--dir DIR` for another folder):

```sh
curl -fsSLo install.sh https://raw.githubusercontent.com/is-equal/nudge/main/install.sh
less install.sh
sh install.sh
```

Windows, into `%LOCALAPPDATA%\Programs\nudge\bin` (`NUDGE_DIR` for another folder):

```powershell
irm https://raw.githubusercontent.com/is-equal/nudge/main/install.ps1 -OutFile install.ps1
Get-Content install.ps1
powershell -NoProfile -ExecutionPolicy Bypass -File .\install.ps1
```

Both install the latest release, or the one of `--version` (`NUDGE_VERSION` on Windows), and every
binary, or only the ones named (`sh install.sh git-mcp`; `NUDGE_SERVERS=git-mcp`). A shortcut
that skips the reading, for those who accept that: `curl -fsSL <url> | sh` and `irm <url> | iex`.

A release up to 0.4.0 has no archive. Install it with the script of its own tag: put `v0.4.0` in
place of `main` in the address.

An alternative for those who already use Go 1.27 or later: `go install
github.com/is-equal/nudge/cmd/nudge@latest`, and the same for `cmd/git-mcp` and
`cmd/filesystem-mcp`. It installs into `GOBIN` (by default `~/go/bin`), which must be on the PATH
that the agent tool sees.

To update, run the same command again, or the update skill. `--version` says where each binary
came from, `(release)` or `(go install)`, so the update keeps the same way and the same folder.
Each plugin passes the lowest server version it needs (`--expect-version`), and an older server
adds a warning to its first answer with the command to update. The `nudge` CLI warns when its
major or minor version is below the kit's. A patch release of the kit only fixes bugs, so the
CLI then shows a note with the same command and never a warning.

## MCP servers

The kit has two MCP servers in Go, in `cmd/` and `internal/`: filesystem-mcp, file tools with
previews, backups and checked writes, and git-mcp, git tools with previews, stable error codes and
the person's own signing and hooks (`docs/mcp/`). Both read less and call less: a read returns one
section of a Markdown file, a deletion takes a list, and `git_restore_files` discards the changes
of some files with a backup that undoes it. Each one is a plugin of the marketplace,
`nudge-filesystem` and `nudge-git` in `plugins/`, so a project takes one, both or none. The setup
skill offers three levels: skills only, the servers available, or the servers required, where it
also blocks the agent's own tools that each server replaces.

The plugin starts the installed binary by name, so it must be on the PATH that the agent tool
sees. The server takes the project folder from the agent tool: `CLAUDE_PROJECT_DIR` in Claude
Code, `roots/list` in Antigravity and the session folder in Codex. It also lowers its response
limit to fit each tool.

## Security

Two generic rules cover security. `security.md` covers code (OWASP ASVS and Cheat Sheets), the
agent's own work (NIST SSDF, OWASP AI Agent Security Cheat Sheet) and secret files.
`dependencies.md` covers third-party code (OpenSSF Concise Guides, ASVS V15 and NIST SSDF, with SCVS
and SLSA as references). They state
outcomes, not tools. Where the sources disagree or give no number, such as a fix deadline or a
licence policy, the project records its own value. The setup skill can ask these values with
plain context and detect the tools the project already has
(`skills/setup/references/security-values.md`).

The setup skill also offers to protect secret files. It writes the chosen patterns to the
project's `nudge.yaml` (`secret_files`), and to each tool's own deny setting, which covers the
tool's own file tools. filesystem-mcp never reads, searches, compares or changes those files, and
git-mcp leaves them out of every patch, blame text and conflict block. Both add the `nudge.yaml` of
the main branch, so going back to a commit from before the file keeps the protection:

```yaml
secret_files:
  - .env
  - .env.*
  - "!.env.example"
```

## Kit blocks

The instruction file (`AGENTS.md`, or `CLAUDE.md` in the Claude-only layout) has a few blocks
that the kit owns, between `<!-- nudge:begin <id> v<N> -->` and `<!-- nudge:end <id> -->`. The
doctor compares them byte for byte with `templates/AGENTS.md`, and the update skill writes them.
To change a block, change the template and raise its version. The rest of the file belongs to
the project.

The instruction lines of each MCP server are a kit block too, `tools-filesystem` and `tools-git`
in `templates/tools.md`. Only a project that requires the server has its block, so the doctor
compares the block when it is there, and warns about lines on a server outside its block.

## Layout

| Path | What |
|---|---|
| `templates/rules/` | Generic rules that a project copies into its rules folder; not in `rules/`, because rules are an Antigravity plugin component that loads into every project ([plugins](https://antigravity.google/docs/plugins); tested) |
| `templates/AGENTS.md` | The instruction file template with the kit blocks |
| `templates/tools.md` | The kit blocks with the instruction lines of the MCP servers |
| `skills/setup/` | Sets up the agent files for the project's agent tools; `references/` has the per-tool steps and the layouts |
| `skills/update/` | Brings the kit copies of a project up to the kit; `nudge sync` is the deterministic part |
| `skills/doctor/` | Checks the agent files of a project; `nudge doctor` is the deterministic part |
| `skills/explain/` | Explains plans, concepts, the project and changes, and checks docs links and diagrams with `nudge explain`; `references/` has the details |
| `agents/` | The specialist agents, with no fact of a project; `.claude/agents/` and `.agents/agents/` have links to them, so this repository uses them too, in Claude Code and Antigravity |
| `cmd/` | The Go commands: the `nudge` CLI, git-mcp and filesystem-mcp |
| `internal/` | Their packages: `skills/` for the part of each skill that the CLI runs, `install/` for the tests of the install scripts, the others for the MCP servers |
| `docs/mcp/` | The tools and the contract of the MCP servers |
| `website/` | The website, in Astro, at <https://is-equal.github.io/nudge/>; its `README.md` says how to run it |
| `plugins/` | One plugin per MCP server, `nudge-filesystem` and `nudge-git`, each with the MCP file of each agent tool |
| `install.sh`, `install.ps1` | Install the binaries of a release on macOS and Linux, or on Windows |
| `scripts/check.sh` | Runs every check of the kit: manifests, version, skills, and the Go tests |
| `scripts/check/` | The kit checks in Go: `manifests`, `skills`, `version` |
| `scripts/build_release.sh` | Builds the binaries of a release for every system |
| `.github/workflows/release.yml` | Checks every pull request and push to `main`, and releases from `main` when the commits call for a new version |
| `.github/workflows/website.yml` | Checks the website, and puts it on GitHub Pages from `main` |
| `.github/dependabot.yml` | Weekly updates of the CI actions, the Go module and the website, after a 7-day cooldown |
| `plugin.json` | The Agent Plugins manifest, read by Codex |
| `.claude-plugin/` | The Claude Code plugin and marketplace manifests |
| `.agents/plugins/marketplace.json` | The Codex marketplace |

## Check

Run `scripts/check.sh` before a commit. It needs only Go 1.27 or later; the tests of `install.ps1`
run when `pwsh` is installed.

## Release

Every pull request, Dependabot's included, and every push to `main` runs the checks on Linux; a
new push cancels the check of the commit before. On `main`, when they pass and the commits since
the last tag call for a release, the workflow writes the new version into every manifest, commits
it as `chore: release vVERSION`, and tags that commit with a GitHub release: one archive
per system, `nudge_VERSION_OS_ARCH.tar.gz` (`.zip` for Windows), for Linux, macOS and Windows
(amd64 and arm64), and their `SHA256SUMS`. Each archive has `nudge`, `git-mcp`, `filesystem-mcp`
and `LICENSE`. GitHub signs that commit, and it starts no new run; pull with `git pull --rebase`
afterwards. There is no release branch and no release pull request. A release is never cancelled,
because a cancel during the upload would leave half an immutable release. When the publication
fails after the commit, run the workflow again by hand (`workflow_dispatch`). The manifests carry
the version because Claude Code keeps each user on its cached copy until the version changes.

The commit types decide the version (Conventional Commits, Semantic Versioning). Nobody writes it
by hand: `scripts/check.sh` fails on a manifest version that no release commit wrote.

| Commits since the last tag | Release |
|---|---|
| `feat!:`, or a `BREAKING CHANGE:` footer | major; minor before 1.0.0 |
| `feat:` | minor |
| `fix:`, `perf:` | patch |
| only `chore:`, `docs:`, `test:`, `ci:`, `refactor:`, `build:`, `style:` | none |

`go run ./scripts/check version --next` names the version that the commits call for. The
repository has immutable releases on, so a published binary cannot be replaced, and the install
scripts trust the `SHA256SUMS` of the release. Keep that setting on.

## Status

Work in progress.
