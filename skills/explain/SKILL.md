---
name: explain
description: Explains things so people understand them - a plan, a concept, the current
  project, a part of it, a change or a proposal - with one method - diagram first, macro to
  micro, short text, sources cited, every fact checked against the code before it is written.
  It draws on Diátaxis, the C4 model and arc42 to shape the content, never the format. The
  result goes where the person wants it - an answer, an artifact, a page, a canvas or slides,
  or the project's docs in their own format (a guide, a page, an ADR). Use it to explain or
  understand a plan, a concept or the project, to write or change a doc, draw a diagram, split
  or merge pages, or find what a change means for the docs. It shows a change to the project's
  files and writes it only after the person's OK. Don't use it for code comments
  alone, commit messages, UI strings or agent instruction files.
compatibility: The checks need the nudge CLI (the kit's install script) and git; rsvg-convert
  renders diagrams to PNG.
---

# Explain

The skill helps people understand: a plan, a concept, the current project or a part of it, a
change, a proposal. Writing the project's docs is one use among them. The method is the same in
every medium:

1. Start from the reader's question and what they need: to learn, to do a task, to look up a
   fact or to understand (Diátaxis).
2. Show the mechanism first: a diagram for parts that talk, a flow, states or data; a table for
   a list. Text adds only what a diagram or a table cannot show.
3. Go from macro to micro (C4): the whole first, with links down to the details.
4. Keep the prose short, in the project's writing rules.
5. Read the code, the config or the source behind each statement before you write it, because a
   doc that says more than the code does is a defect.
6. Cite the sources at the end: files for facts about the code, pages for outside facts.

## 1. Find the project's docs setup

Before the first change, find these and read the parts that the task needs:

| Thing | Where to look |
|---|---|
| Docs folder | `docs/` or a folder that the instruction file or the README names |
| Docs conventions | a conventions page in the docs folder, or the docs section of the instruction file |
| Diagram conventions | a diagrams page or section next to the docs conventions |
| Writing rules, glossary | the rules folder of the agent files; a glossary page in the docs folder |
| Language, page templates | the docs conventions; else the existing pages |

The project's files always win over this skill. If they disagree with it, follow them and say
so in the report.

The models in [references/models.md](references/models.md) (Diátaxis, C4, arc42) help to
explain and to understand; they shape the content, never the format. The format is the one the
person or the project uses: an answer, a guide, a page, an ADR, a README section. Where the
project has no diagram conventions, use [references/diagrams.md](references/diagrams.md). The
skill creates no file that the task did not ask for.

## 2. Pick the medium from the purpose

| Purpose | Medium |
|---|---|
| A fact of the project that stays (how a part works, a guide, a decision) | the project's docs, in its format (for example Markdown and SVG) |
| Exploration, research, planning, a proposal or a review for people | the medium that the tool offers: an artifact, a page, a canvas or slides; else a Markdown file outside the repository |
| Impact of a change | files in a scratch folder, outside the repository |

If the purpose is not clear, ask. A view made for review is never the source of the project's
docs: an accepted proposal moves into the docs in their own format.

## 3. Do the task

Before you write in the project, show the person the full diff, with the files that you create, move
or delete, and write only after their OK. A request to write a doc is not yet that OK, because the
person has not seen the text. Show a later change that this OK does not cover, such as a fix of a link in
another file, and ask again. If you cannot ask, leave the project as it is and return the diff. An
answer in the chat and a file outside the repository need no OK.

- **Write or change a doc.** Use the format that the person asks for or the project uses (a
  guide, a page, an ADR), with its template and frontmatter when it has them. Let the models
  shape the content: what the reader needs, and the level. Update the docs that point to a
  moved fact.
- **Explain a system or a part.** Ask the arc42 questions of
  [references/models.md](references/models.md) that the reader needs, start from a C4 context or
  container view, and go down only where it helps.
- **Draw or change a diagram.** One diagram per mechanism, at one C4 level, in the format of
  the diagram conventions or [references/diagrams.md](references/diagrams.md). For SVG, copy
  the pieces of [references/svg-snippets.md](references/svg-snippets.md) in the project's
  colors and font, then run `nudge explain check-svg --png <scratch> <file>`, fix every `FILE` finding,
  open the PNG and check it. Treat the `-v` layout estimates as hints.
- **Restructure** (split, merge, move a section, rename rule IDs): follow
  [references/restructure.md](references/restructure.md), so no rule and no link is lost.
- **Impact of a change:** follow [references/impact.md](references/impact.md).
- **Exploration or proposal:** follow [references/proposals.md](references/proposals.md).

## 4. Before you finish

1. For a change in the repository, fix every broken reference that `nudge explain check-links` lists. A
   reference that is not a link to fix (an example path, a page planned on purpose, or a
   reference in a file that must never change, such as an applied migration) stays: name each
   one and its reason in the report. In CI, leave files with test data or example paths out with
   `--exclude-path GLOB`, for example `--exclude-path '*.test.mjs'`. If the project keeps the
   references that stay in a file, pass it with `--baseline FILE`: the run then lists only the
   new ones and the ones that are gone, so a new one does not hide behind the count.
2. `nudge explain check-svg` reports no `FILE` problem for the SVGs you changed, and you looked at their
   PNGs.
3. For a big change (a new area page, a split, a rename across pages), ask a new agent for an
   independent review. Give it only the diff, the docs and diagram conventions, the writing
   rules and the goal, never your conclusions. Check each finding against the files before you
   act on it.
4. Commit the way the project's instruction file says.

## Checks

The checks are commands of the `nudge` CLI, which must be on `PATH`. If it is missing, or its
first line warns that it is older than the kit, show the person the install command for their
system from the kit's README (Install) and let them run it; run it yourself only after their
explicit OK. Run them from the repository root. Each one prints its usage with `--help`. `check-links` and
`check-svg` take `--docs DIR` (default: the first of `docs`, `doc` or `documentation` that
exists). The project's values, such as the SVG font, are flags; they come from the project's
conventions. A flag with several values is repeated or takes commas (`--roots a,b`).

| Command | Checks |
|---|---|
| `nudge explain check-links` | links, bare paths, anchors and quoted section names, in the docs, code and agent files |
| `nudge explain check-svg` | the file rules of hand-written SVG; layout estimates with `-v`; PNG with `--png DIR` |
| `nudge explain check-split ORIGINAL NEW...` | every table row and list item of the original is still in a new page |
| `nudge explain docs-folder` | prints the docs folder |
