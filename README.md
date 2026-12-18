# nudge

A small kit of plain instructions for AI coding agents: generic rules, a few skills and an
`AGENTS.md` template. It nudges a project toward good practice without boxing the agent in, and it
works with any agent that reads `AGENTS.md` and Agent Skills.

## Principles

- Plain Markdown, short and clear. No tool tricks, so it keeps working with new models and tools.
- The kit holds the method; each project holds its own facts.
- A generic skill finds out how the project works and follows it. It never imposes a layout.
- Nothing changes a global or machine setting. Every change to a project is shown before it is written.

## Install

| Tool | Command | Tested |
|---|---|---|
| Claude Code | a local directory marketplace with a clone of the kit, in a project | yes |
| Claude Code | `/plugin marketplace add is-equal/nudge`, then `/plugin install nudge@nudge` | not yet, because the repository is not published |
| OpenAI Codex | a local marketplace with a clone of the kit | yes; needs the Agent Plugins schema 1.0.0 |
| OpenAI Codex | `codex plugin marketplace add is-equal/nudge` | not yet |
| Antigravity | `agy plugin install <path of a local clone>` | yes |
| Antigravity | `agy plugin install https://github.com/is-equal/nudge` | not yet |

The tests installed the plugin from a local copy, because the repository is not on GitHub
yet. Other agent tools get support when someone uses them, from each tool's official
docs.

The plugin carries only the skills. The rules and the `AGENTS.md` template are copied into each
project, because Claude Code and Codex plugins cannot carry rules, and a rule in the project
also reaches CI, reviewers and people without the plugin. The setup skill can declare the plugin
in the project's Claude Code and Codex settings, so each collaborator is offered it.

## Use

| Skill | When |
|---|---|
| setup (`/nudge:setup` in Claude Code) | A project without nudge, or to add or remove an agent tool. It reads the project, asks which agent tools it supports and only what it could not find, shows the diff and writes after your OK. |
| update (`/nudge:update`) | After the plugin updates, or when the doctor reports drift from the kit. |
| doctor (`/nudge:doctor`) | To check the agent files, for example before a commit that changes them. |
| explain (`/nudge:explain`) | To understand or explain a plan, a concept, the project or a change: diagram first, macro to micro, every fact checked against the code. The result goes where you want it (an answer, an artifact, a page, slides, or the project's docs in their own format); saving it is your choice. It also checks docs links and diagrams, and restructures pages. |

The doctor script also runs alone, for example in CI:
`python3 skills/doctor/scripts/doctor.py ai PATH [--changed]` (exit code 1 on an error).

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
   rules, explains the changes and writes them after your OK. The script also runs alone:
   `python3 skills/update/scripts/sync.py [--check | --apply] [PATH]` (`--check` exits with 1
   when a copy differs from the kit).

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
their choice. The skill creates no template in the project. The scripts in
`skills/explain/scripts/` check links, SVG diagrams and
splits. They keep no config file: the project's values are flags, and the agent judges each
broken reference that the link check lists.

## Security

Two generic rules cover security. `security.md` covers code (OWASP ASVS and Cheat Sheets), the
agent's own work (NIST SSDF, OWASP AI Agent Security Cheat Sheet) and secret files.
`dependencies.md` covers third-party code (OpenSSF Concise Guides, ASVS V15 and NIST SSDF, with SCVS
and SLSA as references). They state
outcomes, not tools. Where the sources disagree or give no number, such as a fix deadline or a
licence policy, the project records its own value. The setup skill can ask these values with
plain context and detect the tools the project already has
(`skills/setup/references/security-values.md`).

## Kit blocks

The instruction file (`AGENTS.md`, or `CLAUDE.md` in the Claude-only layout) has a few blocks
that the kit owns, between `<!-- nudge:begin <id> v<N> -->` and `<!-- nudge:end <id> -->`. The
doctor compares them byte for byte with `templates/AGENTS.md`, and the update skill writes them.
To change a block, change the template and raise its version. The rest of the file belongs to
the project.

## Layout

| Path | What |
|---|---|
| `templates/rules/` | Generic rules that a project copies into its rules folder; not in `rules/`, because rules are an Antigravity plugin component that loads into every project ([plugins](https://antigravity.google/docs/plugins); tested) |
| `templates/AGENTS.md` | The instruction file template with the kit blocks |
| `skills/setup/` | Sets up the agent files for the project's agent tools; `references/` has the per-tool steps and the layouts |
| `skills/update/` | Brings the kit copies of a project up to the kit; `scripts/sync.py` is the deterministic part |
| `skills/doctor/` | Checks the agent files of a project; `scripts/doctor.py` is the deterministic part |
| `skills/explain/` | Explains plans, concepts, the project and changes, and checks docs links and diagrams; `scripts/` has the checks, `references/` the details |
| `cmd/`, `internal/` | Two MCP servers in Go, git-mcp and filesystem-mcp, not yet in the plugin; `docs/mcp/` describes their tools and contract |
| `tests/` | Unit tests of the doctor, the sync script and the docs scripts |
| `scripts/check.sh` | Runs every check of the kit: manifests, skills, tests and the MCP servers |
| `scripts/next_version.py`, `scripts/build_release.sh` | Decide the next release version and build the MCP server binaries for every system |
| `.github/workflows/release.yml` | Checks every push to `main` and releases when the commits call for it |
| `.github/dependabot.yml` | Weekly updates of the CI actions and the Go module, after a 7-day cooldown |
| `plugin.json` | The Agent Plugins manifest, read by Codex |
| `.claude-plugin/` | The Claude Code plugin and marketplace manifests |
| `.agents/plugins/marketplace.json` | The Codex marketplace |

## Check

Run `scripts/check.sh` before a commit. It needs Python 3 and Go 1.25 or later.

## Release

Every push to `main` runs the checks on Linux. When they pass and a commit since the last tag
calls for a release, the workflow tags the version and publishes a GitHub release with the
binaries of git-mcp and filesystem-mcp for Linux, macOS and Windows (amd64 and arm64) and their
`SHA256SUMS`. There is no release branch and no pull request.

The commit types decide the version (Conventional Commits, Semantic Versioning):

| Commits since the last tag | Release |
|---|---|
| `feat!:`, or a `BREAKING CHANGE:` footer | major; minor before 1.0.0 |
| `feat:` | minor |
| `fix:`, `perf:` | patch |
| only `chore:`, `docs:`, `test:`, `ci:`, `refactor:`, `build:`, `style:` | none |

`python3 scripts/next_version.py` prints the version that the next push would release.

## Status

Work in progress.
