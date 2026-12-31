---
name: setup
description: Sets up the agent instruction files of a project for the agent tools that the team
  uses (Claude Code, Codex, Antigravity) - the instruction file from the nudge
  template, the generic rules, the files that each tool needs and, if wanted, secret-file
  protection, a project-level plugin declaration and the kit's MCP servers. It can run again to
  add or remove a tool.
  It shows the full diff and writes only after the person's OK. Use it on a project without
  nudge, or to add or remove an agent tool. Don't use it to bring the kit copies up to date
  (use the update skill), to check the files (use the doctor skill), or to write code, docs or CI.
---

# Set up agent instructions

This skill has one job: create and keep the agent instruction files of a project for its agent
tools. Folders, languages, tools and CI stay the person's choice, and this skill changes nothing
else. Running it again is safe: it does only the steps that are missing, and it never redoes or
overwrites a file without showing the diff and getting the person's OK.

The kit files are in the kit root, two folders above this file: `templates/AGENTS.md` and
`templates/rules/`. If they are not there, the skill was installed without the kit: say that
setup needs the whole kit (the plugin or a clone of the kit repository) and stop.

## Steps

1. Find the state of the project:
   - `AGENTS.md` with nudge blocks: the shared layout.
   - Else `CLAUDE.md` with nudge blocks: the Claude-only layout, even next to an `AGENTS.md`
     of another tool.
   - Neither: a new project. An `AGENTS.md` or `CLAUDE.md` without nudge blocks keeps its
     content; the kit blocks and sections are added around it.
2. Check the `nudge` CLI with `nudge version`. If it is missing, or warns that it is older than
   the kit, show the install command for the person's system from the kit's README
   (Install), and run it only after their explicit OK. If the project already uses nudge, run
   `nudge sync --check --kit <kit root>`. If it exits with 1, a kit copy differs from the
   installed kit (an older copy or a local edit) or a kit block is missing or doubled: report
   its lines and suggest the update skill. Do not update them here.
3. Read the project: the README, the manifests and lock files, the build and test scripts, the
   CI config and the agent files. Run no command in this step except the one above; only read
   files, because a build or an install writes to the project or to the home folder, except the
   commands of step 2.
4. Find the agent tools. Take the line `Agent tools: ...` of the instruction file, or else the
   tools whose files the project has ([references/tools.md](references/tools.md), "Detect").
   List the facts that you found, each with its source, for example "`make test`: Makefile,
   target `test`".
5. Ask, in one message, in two parts:
   - The facts that you did not find, and only those: usually the language of docs, code and
     commits, the commit style and the actions that need the owner's approval.
   - Every setup choice, always, even an optional one and even when the project already uses
     nudge, so the person learns what the kit offers. On a project that uses nudge, show what is
     set up now for each choice and offer to add, change or remove it. Each one comes with its
     plain context from the choices below:
     1. which agent tools the project supports, with the found tools as the suggestion, and why:
        each tool reads its own files, so setup writes only the files of the chosen tools;
     2. whether to declare the nudge plugin in the project;
     3. which MCP servers the project uses, none, one or both, and at which level;
     4. whether to protect secret files;
     5. whether to record the security values.
6. Pick the layout from the tools ([references/layouts.md](references/layouts.md)). If the
   layout changes, plan the move in that file.
7. Build the change, described below. For a tool that the person removes, list each file that
   would be deleted, and delete only the files that setup made.
8. Show the full diff: a unified diff per file, and a command line for each move and link.
9. Write only after the person's OK. Then run the doctor skill and report its result.

## The change

- The instruction file (`AGENTS.md`, or `CLAUDE.md` in the Claude-only layout) from
  `templates/AGENTS.md`:
  - Copy each `nudge:begin` ... `nudge:end` block exactly, markers included, because the doctor
    and the update skill compare it byte for byte with the kit.
  - Fill the project sections with the facts and the answers, and remove the guidance comments.
  - End the Project section with the line `Agent tools: <tools>.`, for example
    `Agent tools: Claude Code, Codex.`, because the doctor and later setup runs read the tools
    from it. A tool with no file of its own, such as Codex, is known only from this line.
  - Name only commands that exist in the project or that the person gave. A command that you
    could not find stays a question; never invent one.
  - Keep one Rule files row for each rule file, with the link to the layout's rules folder; a
    rule with `paths:` names the same patterns in its row.
- The rules folder of the layout: the kit's generic rules, unchanged. For a language or file
  type that the project uses, offer a specialized rule, and follow
  `templates/rules/agent-instructions.md`, section "A new specialized rule". Write none without
  an answer. Start a new rule with the frontmatter of that rule file, section "Where an
  instruction lives".
- Existing agent files of other tools (for example a `CLAUDE.md` or a rules folder): keep their
  content. Move a project fact into the instruction file, or keep a tool-only line in the tool's
  own file. Never replace a file or a folder that has content; show each move in the diff.
- The steps of each chosen tool in [references/tools.md](references/tools.md), only the steps
  that are missing.
- The line `HANDOFF.md` in the project's `.gitignore`.

## Setup choices

Step 5 asks each one, with plain context: what it does, why, and what each person still does.
Skip one only when the person says so.

- Secret-file protection:
  1. Start from the list in [references/secret-files.md](references/secret-files.md). Keep the
     entries that fit the project's stack, show the list, and let the person add or remove
     entries.
  2. Write the list to `nudge.yaml` at the project root, under `secret_files`, in gitignore
     syntax (merge into the file; keep its other keys). filesystem-mcp refuses to read, search,
     compare or change those files, and git-mcp leaves them out of patches, blame text and
     conflict blocks, in every agent tool, because the tool's own deny rules do not cover MCP
     tools. Both also read the `nudge.yaml` of the main branch, so say that the file protects a
     checkout of an older commit only once it is on the main branch. It takes effect when the
     agent tool restarts.
  3. Also write each chosen tool's own setting, which covers its own file tools and, where the
     tool says so, its shell: the setting of each tool is in
     [references/tools.md](references/tools.md), "Secret files". Read the tool's current docs
     first, because these settings change between versions. Use settings, never a hook script.
  4. Write the project's settings only, never a user or global setting.
  5. If a tool has no project setting, say so, and say what still protects the files:
     filesystem-mcp, and the tool's sandbox. A line of text in the instruction file does not
     protect a file.
- Plugin declaration: declare the nudge plugin in the project's settings, so each collaborator
  is offered the skills when they open the project. Each person still accepts it once (trust
  the folder, install or enable the plugin). The format of each tool is in
  [references/tools.md](references/tools.md). Merge it into an existing settings file; never
  replace the file.
- MCP servers: the kit has two MCP servers, filesystem-mcp (file tools with previews, backups
  and checked writes) and git-mcp (git tools with previews and stable error codes, with the
  person's own signing and hooks). Each is a plugin of the kit's marketplace, `nudge-filesystem`
  and `nudge-git`, so the project can take one, both or none, and add or remove one later by
  running setup again. To remove one, take out its plugin declaration, its blocked tools and its
  kit block in the instruction file. Offer three levels:
  1. skills only: no MCP plugin;
  2. available: declare the chosen MCP plugins as in the plugin declaration; the agent may still
     use its own tools;
  3. required: also write the kit block of each chosen server, whose lines tell the agent to
     use its tools ([references/tools.md](references/tools.md), "Instruction lines"). The
     agent's own tools stay: they serve images, PDFs, notebooks and the agent's own folders,
     and a block also breaks pipes and builds. Block them only when the person asks, with the
     costs that the section of the tool gives. For Claude Code, offer the allow rules of the
     servers' read-only tools too, as a choice.
  The steps of each tool are in [references/tools.md](references/tools.md); they include the
  command that installs each plugin, for example `/plugin install nudge-git@nudge` in Claude
  Code. Each plugin starts its server by name, so the binary must be on the `PATH` that the
  agent tool sees: check with `git-mcp --version` and `filesystem-mcp --version`. When one is
  missing, or older than the `--expect-version` in its plugin's MCP files, show the install
  command of the person's system from the kit's README (Install) and let them run it; run it
  yourself only after their explicit OK. The skills never need the servers.
- Security values: the rules `security.md` and `dependencies.md` leave some values to the
  project, because the official sources disagree or give no number. If the person opts in:
  1. List the tools that the project already has (an update bot, lock files, an audit script, a
     secret scan) and the outcome that each one covers, from the files only.
  2. Ask the open points that fit the project, each with what it is, the options with their
     sources, and a suggestion fitted to the project
     ([references/security-values.md](references/security-values.md)).
  3. Record the answers where the project keeps its decisions; if it has no place, suggest a
     decisions section in a security page of its docs.
