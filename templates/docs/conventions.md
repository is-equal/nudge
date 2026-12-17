---
title: Docs conventions
description: The page kinds, levels, page skeleton, reference pages, rule IDs, frontmatter and decisions of the docs.
status: implemented
updated: <YYYY-MM-DD>
tags: [conventions, docs]
---

# Docs conventions

The docs are living documents: they describe the system as it is and as it is planned. When the
code or a decision changes, update the right page in the same change. The source of the docs is
the files in this folder; a rendered page, an artifact or slides are views made from them.

## Page kinds

Each page has one purpose (Diátaxis), because a page that mixes steps and reasons is hard to
scan.

| Folder | Kind | Answers |
|---|---|---|
| `architecture/` | explanation and reference | how a part works, its rules and why |
| `guides/` | how-to | the steps of one task, one task a file |

## Levels

Explanation pages go from macro to micro (C4). The first line of a page links to the level
above, and the page links down to its detail pages.

| Level | Shows | Where |
|---|---|---|
| Context | the system, its people and the outside systems | the top page |
| Containers | the apps, the services, the stores | the top page |
| Components | the parts of one container | the first page of an area |
| Dynamic, state, data | one flow, the states of one thing, the data of one owner | the page of that thing |

## Page skeleton

An explanation page follows this order and leaves out a part with nothing to say. A flow
heading names the flow, because code comments link to the headings.

1. Purpose and context: the line `Up: [<page>](<link>).` and one short paragraph.
2. `## Parts`: a diagram and a table of the building blocks.
3. One section for each main flow: its diagram, then its rules.
4. `## Data`: what lives where, and the relations.
5. `## Critical rules`: security, errors and performance, as a table with rule IDs.
6. `## Decisions`: the decision and its reason. Remove a replaced decision; git keeps the
   history.
7. `## Risks and open points`.
8. `## Sources`, as a numbered list.

Write a page mostly as diagrams and tables, and keep the prose near 300 words, because a reader
scans a table faster. Use a table for a list and a diagram only for a mechanism.

## Reference pages

When a catalog makes a page pass the prose budget, move it to `<page>-reference.md` next to it.

1. Move long tables and lists with the same section heading, so an anchor only changes file.
2. The main page keeps the diagrams, the critical rules, the decisions and a 1–3 line summary of
   each moved section with a link to it.
3. Lose no rule: every table row and list item of the original is on one of the two pages.
4. Update every reference to a moved anchor: docs, code comments and agent files.

## Rule IDs

A rule that a review or a test cites gets an ID: a prefix and a number (`SY3`). An ID is never
reused.

1. Each page has its own prefix of two to four letters that no other page uses.
2. A page that cites an ID of another page links to it on the same line.
3. Search the whole repository for a prefix before you create or rename it.

## Frontmatter

Every page starts with YAML frontmatter:

```yaml
---
title: Short title
description: One sentence of up to 40 words that names the topics (used by search).
status: planned | in-progress | implemented | deprecated
updated: YYYY-MM-DD
tags: [area, topic]
related:
  - area/other-page.md   # paths relative to the docs folder
---
```

The description names the topics; it does not repeat the rules or the numbers, because a long
description gets out of date.

## Decisions

Each page keeps the reasons of its choices in a `## Decisions` section: what we chose, why, and
the trade-off. Do not write who decided or when, because git keeps it. There are no separate
decision records.
