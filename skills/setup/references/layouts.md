# Layouts

The tools of the project choose where its agent files live, so a project with one tool has one
set of files.

| Tools | Instruction file | Rules | Skills | Links |
|---|---|---|---|---|
| Claude Code only | `CLAUDE.md` (kit blocks and project sections) | `.claude/rules/` (files) | `.claude/skills/<name>/` (folders) | none |
| Any other tool, or more than one | `AGENTS.md` | `.agents/rules/` | `.agents/skills/<name>/` | for Claude Code: `CLAUDE.md` with `@AGENTS.md`, `.claude/rules` and one link per skill |

- Both layouts come from the same template, `templates/AGENTS.md`. In the Claude-only layout,
  write it as `CLAUDE.md`, and link the Rule files rows to `.claude/rules/`.
- The doctor and the update skill find the layout themselves: an `AGENTS.md` with nudge blocks
  means the shared layout; else a `CLAUDE.md` with nudge blocks means the Claude-only layout.
  An `AGENTS.md` without nudge blocks belongs to another tool and does not count.

## Move from Claude-only to the shared layout

Do this when the person adds a tool to a Claude-only project. Show the whole plan and the diff,
and run it only after the person's OK. Use `git mv` in a git project, so the history follows
the files.

1. `git mv CLAUDE.md AGENTS.md`, then change the Rule files links from `.claude/rules/` to
   `.agents/rules/`, and update the line `Agent tools: ...`.
2. Move each line that only Claude Code understands (for example an `@` import of another file
   or a Claude Code setting) from `AGENTS.md` to a new `CLAUDE.md`.
3. Write `CLAUDE.md` with the line `@AGENTS.md` first and those Claude-only lines below it.
4. `mkdir -p .agents/rules .agents/skills`, then `git mv .claude/rules/* .agents/rules/` and
   `git mv .claude/skills/<name> .agents/skills/<name>` for each skill.
5. Remove the empty `.claude/rules/` folder, then create the links of the Claude Code section of
   [tools.md](tools.md).
6. Do the steps of the added tool.

## Move from the shared layout to Claude-only

Do this only when the person removes every tool but Claude Code and asks for the move. Explain
that the other tools then lose the files that they read.

1. Remove the links `.claude/rules` and `.claude/skills/<name>`.
2. `git mv .agents/rules .claude/rules`, and `git mv .agents/skills/<name> .claude/skills/<name>`
   for each skill.
3. Put the Claude-only lines of `CLAUDE.md` into `AGENTS.md`, then `git rm CLAUDE.md` and
   `git mv AGENTS.md CLAUDE.md`.
4. Change the Rule files links to `.claude/rules/`, and set `Agent tools: Claude Code.`
5. Remove the files of the removed tools that setup made, listed one by one in the plan.
