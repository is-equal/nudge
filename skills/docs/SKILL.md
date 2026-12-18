---
name: docs
description: Writes and checks documentation with one method - diagram first, macro to micro,
  short text, sources cited, every fact checked against the code before it is written. It
  serves the project's docs in the repository. It also serves exploration, research, planning
  and proposals in the medium that the tool offers, such as an artifact, a page, a canvas or
  slides. It follows the project's own docs conventions and fills their gaps with Diátaxis,
  the C4 model and arc42. Use it to write or change a doc page, draw a diagram, split or merge
  pages, or rename rule IDs. Use it also to find what a change means for the docs, or to present
  an exploration or a proposal. Don't use it for code comments alone, commit messages, UI
  strings or agent instruction files.
compatibility: The scripts need Python 3 and git; rsvg-convert renders diagrams to PNG.
---

# Docs

The method is the same in every medium:

1. Start from the reader's question and the purpose of the text, and give each page one kind
   (Diátaxis): tutorial, how-to, reference or explanation.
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

Where the project has no convention, use the models in [references/models.md](references/models.md)
(Diátaxis, C4, arc42, decisions) and the drawing rules in
[references/diagrams.md](references/diagrams.md). They guide the work and create no file in the
project. If the person wants conventions of their own, help them write them from those models,
in the project's language and folder, after their OK.

## 2. Pick the medium from the purpose

| Purpose | Medium |
|---|---|
| A fact of the project that stays (how a part works, a guide, a decision) | the project's docs, in its format (for example Markdown and SVG) |
| Exploration, research, planning, a proposal or a review for people | the medium that the tool offers: an artifact, a page, a canvas or slides; else a Markdown file outside the repository |
| Impact of a change | files in a scratch folder, outside the repository |

If the purpose is not clear, ask. A view made for review is never the source of the project's
docs: an accepted proposal moves into the docs in their own format.

## 3. Do the task

- **Write or change a page.** Pick its kind and its level
  ([references/models.md](references/models.md)), and follow the shape of that kind, or the
  project's template when it has one. Set the frontmatter that the conventions ask for. Record
  a decision in the page's decisions section in the same change, and update the pages that link
  to a moved fact.
- **Write an architecture overview.** Ask the arc42 questions of
  [references/models.md](references/models.md) and write only the ones the project can answer,
  with a C4 context and container diagram.
- **Draw or change a diagram.** One diagram per mechanism, at one C4 level, in the format of
  the diagram conventions or [references/diagrams.md](references/diagrams.md). For SVG, copy
  the pieces of [references/svg-snippets.md](references/svg-snippets.md) in the project's
  colors and font, then run `check_svg.py --png <scratch> <file>`, fix every `FILE` finding,
  open the PNG and check it. Treat the `-v` layout estimates as hints.
- **Restructure** (split, merge, move a section, rename rule IDs): follow
  [references/restructure.md](references/restructure.md), so no rule and no link is lost.
- **Impact of a change:** follow [references/impact.md](references/impact.md).
- **Exploration or proposal:** follow [references/proposals.md](references/proposals.md).

## 4. Before you finish

1. For a change in the repository, fix every broken reference that `check_links.py` lists. A
   reference that is not a link to fix (an example path, a page planned on purpose, or a
   reference in a file that must never change, such as an applied migration) stays: name each
   one and its reason in the report.
2. `check_svg.py` reports no `FILE` problem for the SVGs you changed, and you looked at their
   PNGs.
3. For a big change (a new area page, a split, a rename across pages), ask a new agent for an
   independent review. Give it only the diff, the docs and diagram conventions, the writing
   rules and the goal, never your conclusions. Check each finding against the files before you
   act on it.
4. Commit the way the project's instruction file says.

## Scripts

The scripts are in [scripts/](scripts/) next to this file. They use only the Python standard
library. Run them from the repository root with their full path, for example
`python3 <this skill's folder>/scripts/check_links.py`. Each one prints its usage with `--help`.
`check_links.py` and `check_svg.py` take `--docs DIR` (default: the first of `docs`, `doc` or
`documentation` that exists). The project's values, such as the SVG font, are flags; they come
from the project's conventions.

| Script | Checks |
|---|---|
| `check_links.py` | links, bare paths, anchors and quoted section names, in the docs, code and agent files |
| `check_svg.py` | the file rules of hand-written SVG; layout estimates with `-v`; PNG with `--png DIR` |
| `check_split.py ORIGINAL NEW...` | every table row and list item of the original is still in a new page |
