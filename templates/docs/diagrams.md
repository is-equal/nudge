---
title: Diagram conventions
description: How to draw the diagrams of the docs as hand-written SVG files - vocabulary, layout, text, file rules and verification.
status: implemented
updated: <YYYY-MM-DD>
tags: [conventions, docs, diagrams, svg]
related:
  - conventions.md
---

# Diagram conventions

Up: [conventions.md](conventions.md). A diagram shows a mechanism: parts that talk, a flow,
states or data relations. A list goes in a table. Diagrams are hand-written SVG, because a
generated layout lets lines cross boxes and looks different in each viewer.

## Vocabulary

| Element | Look | Use |
|---|---|---|
| Component | white rounded box, 2 px ink `#1A1A1A` line, bold name, soft second line | a part of our code |
| Sensitive part | the box filled `#FFE8A3` | holds a secret, a token or personal data |
| Platform part | the box filled `#ECEAE4` | the OS, a library, an outside service |
| Our server | the box filled `#1A1A1A`, white text | a server that we run |
| Store | a cylinder filled `#F2EFE6` | a database, a file, a bucket |
| Group | dashed box, fill `#F6F4EE`, line `#C9C5BA`, title at the top left | a layer, a package, a host |
| Arrow | 1.6 px ink line, filled head, always labeled | a call or data; dashed for an answer or a later step |
| Highlight | 3 px `#C2255C` outline 4 px outside the box | only in a copy made for an impact analysis |

## Layout

1. Draw on a 10 px grid. Boxes are 40 to 72 px high with a 10 px radius; groups have a 14 px
   radius. Keep at least 20 px between boxes.
2. Give a labeled arrow at least the label width plus 20 px on each side, and at least 80 px.
   Keep 4 to 8 px between a label and its line, and 12 px between a text and a box edge.
3. Draw orthogonal lines. A line never crosses a box or a label.
4. Start at the top left. A flow runs left to right or top to bottom.
5. Paint a white background rect with a 16 px radius first, so the diagram reads on a dark page.
6. Keep the width at most 960 px, because a docs viewer shows a page about that wide.

## Text

1. Font: `Inter, Segoe UI, system-ui, sans-serif`. Names in 14 px bold; second lines and labels
   in 12 px `#55534D`; group titles in 15 px bold.
2. Put a label on the free side of its line, never on it, in at most 5 words.
3. Use the names of the code and of the glossary.
4. Estimate 8 px a character at 14 px bold and 6.5 px at 12 px.

## File rules

1. One file per diagram, `diagrams/<name>.svg` next to its page, embedded with
   `![alt text](diagrams/<name>.svg)`.
2. No script, no `foreignObject`, no image, no link and no external file, because a viewer
   shows an embedded SVG as an image.
3. The root has `role="img"` and an `aria-label`, and its first child is a `<title>`. The alt
   text says what the diagram shows.
4. Every `id` starts with the file's own prefix (`lg-a`), because two SVGs on one page with the
   same `id` break the second one.

## Verification

Render each new or changed diagram and look at the image before the commit. The `check_svg.py`
script of the docs skill checks the file rules, estimates the layout and renders a PNG.

1. No text overlaps another text or a line.
2. No line crosses a box or a label.
3. Every arrow has a label, and every label is readable.
4. The diagram matches the text and the code of its page.
