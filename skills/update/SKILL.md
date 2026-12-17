---
name: update
description: Brings a project that already uses nudge up to the installed kit version - the kit
  blocks of AGENTS.md (or CLAUDE.md) and the generic rules. It shows the diff, explains it in
  plain words and writes only after the person's OK. Use it after the nudge plugin updates, or
  when the doctor reports that a kit block or a generic rule differs from the kit. Don't use it
  on a new project or to add or remove an agent tool (use the setup skill), or to fix project
  sections (use the doctor skill).
compatibility: Requires Python 3 and the whole nudge kit (the plugin or a clone).
---

# Update the kit copies

This skill has one job: make the project's copies of the kit equal to the installed kit. The
copies are the kit blocks (`<!-- nudge:begin <id> vN -->` ... `<!-- nudge:end <id> -->`) of the
project's instruction file and the generic rules in its rules folder. Every other line belongs
to the project, and this skill does not change it.

## Steps

1. From the project root, run
   `python3 <this skill's folder>/scripts/sync.py --check`.
   It writes nothing. Exit code 0 means the copies equal the kit: say so and stop. Exit code 2
   means a usage error, no kit, no nudge files (neither `AGENTS.md` nor `CLAUDE.md` has nudge
   blocks) or a file that is not UTF-8: report the message and stop.
2. Show the diff. Then explain each change in plain words: which block or rule changed, what an
   agent now does differently, and why, if the kit says why.
3. If a generic rule has a line that the kit does not have, it may be a local edit. Say that the
   update removes it, and offer to move the line to the project instructions or a project rule
   first.
4. Ask for the person's OK. Apply nothing without it.
5. Run the script again with `--apply`. It writes the kit version of each kit block and each
   generic rule, adds a missing generic rule and prints what it changed. It writes nothing when a
   kit block appears twice, and it skips a file that is a link or lies outside the project: show
   these lines to the person and fix them by hand, with their OK.
6. If the script reports a missing kit block, show the kit text and propose where it goes in
   the instruction file, as a diff. Write it only after the person's OK.
7. If the script added a generic rule, propose its row in the Rule files table of the
   instruction file, with the row of `templates/AGENTS.md`, as a diff. The table is a project
   section, so the script does not write it. Write the row only after the person's OK.
8. Run the doctor skill and report its result.
