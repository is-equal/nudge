---
name: doctor
description: Checks a project's agent instruction files (AGENTS.md or CLAUDE.md, rule files,
  skills, HANDOFF.md) against the nudge kit and the project's agent tools, reports ok, warn and
  error lines, and proposes fixes as diffs. It changes nothing without the person's OK. Use it on
  a project that already uses nudge, or before a commit that touches agent files. Don't use it on
  a project without nudge (use the setup skill), to bring the kit copies up to date (use the
  update skill), or to review code, docs or tests.
compatibility: Requires the nudge CLI (the kit's install script) and git.
---

# Doctor

Arguments: `[ai] [PATH] [--changed]`. Only the `ai` layer exists now; the `docs`, `code` and
`tests` layers come later. If the person asks for one of them, say that it is not available yet.

## Steps

1. Run the CLI from the project root:
   `nudge doctor ai [PATH] [--changed] --kit <this skill's folder>/../..`.
   `nudge` must be on `PATH`. If it is missing, or its first line warns that it is older than the
   kit, show the person the install command for their system from the kit's README (Install) and
   let them run it; run it yourself only after their explicit OK.
   It writes nothing, and it exits with 1 when it finds an error. It finds the layout itself
   from the file with nudge blocks: `AGENTS.md` and `.agents/`, or, for a project that uses only
   Claude Code, `CLAUDE.md` and `.claude/`. It checks only the files of the agent tools that the line `Agent tools: ...` names,
   or, without that line, the tools whose files the project has.
2. Do the judgment checks that a script cannot do. Check only the changed agent files that the
   script lists with `--changed`, or the files under PATH. Without either, check the agent files
   of the project. Look for:
   - a skill that imposes a fixed folder, file name or tool when that is not its one job;
   - a rule that is duplicated, or that conflicts with another rule;
   - a project fact inside a generic rule;
   - a rule that names a category, such as "small" or "risky", with no test and no example;
   - a `HANDOFF.md` with more than the sections Now, Waiting for the owner and Next, or longer
     than one screen.
   The measure is the project's copy of `agent-instructions.md`, or the kit's copy in
   `templates/rules/` if the project has none.
3. Report the script's lines first, then each judgment finding with its file and line.
4. Propose a fix for each finding as a diff. Apply none without the person's OK. If a kit block
   or a generic rule differs from the kit only because the kit is newer, propose the update
   skill instead of a hand edit.
5. For conflicts in instruction text in general, also suggest the tool's own audit, if it has
   one, for example `/doctor prompt-audit` in Claude Code
   (https://code.claude.com/docs/en/memory, section "Audit your instruction files").
