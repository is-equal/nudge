---
name: update
description: Brings a project that already uses nudge up to the installed kit version - the kit
  blocks of AGENTS.md (or CLAUDE.md) and the generic rules. It shows the diff, explains it in
  plain words and writes only after the person's OK. Use it after the nudge plugin updates, or
  when the doctor reports that a kit block or a generic rule differs from the kit. Don't use it
  on a new project or to add or remove an agent tool (use the setup skill), or to fix project
  sections (use the doctor skill).
compatibility: Requires the nudge CLI (the kit's install script) and the whole nudge kit (the plugin or
  a clone).
---

# Update the kit copies

This skill has one job: make the project's copies of the kit equal to the installed kit. The
copies are the kit blocks (`<!-- nudge:begin <id> vN -->` ... `<!-- nudge:end <id> -->`) of the
project's instruction file, the blocks of its MCP servers included, and the generic rules in its
rules folder. Every other line belongs
to the project, and this skill does not change it.

## Steps

1. From the project root, run
   `nudge sync --check --kit <this skill's folder>/../..`.
   `nudge` must be on `PATH`. If it is missing, or its first line warns that it is older than the
   kit, show the person the install command for their system from the kit's README (Install) and
   let them run it; run it yourself only after their explicit OK.
   It writes nothing. Exit code 0 means the copies equal the kit: say so and stop. Exit code 2
   means a usage error, no kit, no nudge files (neither `AGENTS.md` nor `CLAUDE.md` has nudge
   blocks) or a file that is not UTF-8: report the message and stop.
2. Show the diff. Then explain each change in plain words: which block or rule changed, what an
   agent now does differently, and why, if the kit says why.
3. If a generic rule has a line that the kit does not have, it may be a local edit. Say that the
   update removes it, and offer to move the line to the project instructions or a project rule
   first.
4. Ask for the person's OK. Apply nothing without it.
5. Run `nudge sync --apply --kit <this skill's folder>/../..`. It writes the kit version of each kit block and each
   generic rule, adds a missing generic rule and prints what it changed. It writes nothing when a
   kit block appears twice, and it skips a file that is a link or lies outside the project: show
   these lines to the person and fix them by hand, with their OK.
6. If it reports a missing kit block, show the kit text and propose where it goes in
   the instruction file, as a diff. Write it only after the person's OK.
7. If it added a generic rule, propose its row in the Rule files table of the
   instruction file, with the row of `templates/AGENTS.md`, as a diff. The table is a project
   section, so the CLI does not write it. Write the row only after the person's OK.
8. Run the doctor skill and report its result. If it warns about lines on an MCP server outside
   its kit block, they are the lines of an older setup: propose, as a diff, to replace them with
   the block of `templates/tools.md`, markers included, and to keep below the block a line that
   the block does not have. Write it only after the person's OK.

## The binaries

The person installs the binaries apart from the plugin, so they can lag behind it. When the
person asks for it, or when `nudge` or an MCP server warns that it is older than the kit:

1. Read the kit version from `<this skill's folder>/../../plugin.json`. For each of `nudge`,
   `git-mcp` and `filesystem-mcp` that is on `PATH`, find where it is (`command -v`, or
   `where.exe` on Windows) and run it with `--version`. The line ends with `(release)`,
   `(go install)` or nothing for a local build.
2. For an older `(release)` binary, propose the install command of the kit's README (Install)
   for the person's system, with the kit version and the folder where the binary already is:
   `--version <kit version> --dir <folder>` for `install.sh`, `NUDGE_VERSION` and `NUDGE_DIR` for
   `install.ps1`. Run it only after the person's OK.
3. For an older `(go install)` binary, show
   `go install github.com/is-equal/nudge/cmd/<binary>@v<kit version>` for the person to run.
   Leave a local build alone.
4. If one name is on `PATH` more than once, say which copy runs and which it hides.
5. Tell the person to restart the agent tool: a running MCP server keeps its old binary.
