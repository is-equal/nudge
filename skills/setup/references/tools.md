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

Sources:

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

Sources:

- `marketplaces.<name>.source_type` (`git | local`), `marketplaces.<name>.source`,
  `plugins.<plugin>.enabled`, trusted projects:
  https://developers.openai.com/codex/config-reference
- `[plugins."my-plugin@local-repo"] enabled = true` and the marketplace name:
  https://developers.openai.com/codex/plugins/build

## Antigravity

Setup: nothing beyond the shared layout. Antigravity reads `AGENTS.md`, `GEMINI.md`,
`.agents/rules/` and `.agents/skills/`. It drops a rule without a known `trigger`, and the kit's rule frontmatter has
one.

Optional secret guard: a `PreToolUse` hook in `.agents/hooks.json` that denies a read of a
secret file. Read the hooks page first, because a hook that fails lets the call through. In the
Antigravity App, workspace hooks run only after the person trusts every folder of the project.

Plugin: no project declaration. Each person installs the plugin once with
`agy plugin install https://github.com/is-equal/nudge`, because a workspace plugin is a
committed copy of the plugin folder, which goes out of date.

Sources:

- `AGENTS.md` and `GEMINI.md` in the workspace:
  https://antigravity.google/docs/customization-discovery
- Plugins, workspace and global install: https://antigravity.google/docs/plugins
- Rules and triggers: https://antigravity.google/docs/rules
- Hooks (`.agents/hooks.json`): https://antigravity.google/docs/hooks

## Other tools

Gemini CLI is not supported: Antigravity CLI replaced it for unpaid and Google One users on
2026-06-18. Add a tool when someone uses it, from the tool's official docs.
