# Page templates

Use these only when the project's docs have no template of their own. Copy the template of the
page kind, then delete every part that has nothing to say. Text in angle brackets is a
placeholder; write the page in the language of the docs. The rules behind each part are in the
docs conventions (the kit default is `templates/docs/conventions.md` of the kit).

## Explanation page (how a part works)

````markdown
---
title: <Area> — <topic>
description: <One sentence of up to 40 words that names the topics of the page.>
status: planned | in-progress | implemented | deprecated
updated: <YYYY-MM-DD>
tags: [<area>, <topic>]
related:
  - <area>/overview.md
---

# <Area> — <topic>

Up: [overview.md](overview.md).

<One short paragraph: the problem, who uses it, what this page covers.>

## Parts

![<What the diagram shows, in one or two sentences.>](diagrams/<name>.svg)

| Part | Code | Role |
|---|---|---|
| <name> | `<path>` | <what it does> |

## <Flow name>

![<alt text>](diagrams/<flow>.svg)

1. <A rule of the flow, with the condition first.>

## Data

| Data | Where it lives | Owner |
|---|---|---|
| `<table>` | <store> | <part> |

## Critical rules

| ID | Rule |
|---|---|
| <PX>1 | <A rule that a test or a review cites.> |

## Decisions

| Decision | Reason |
|---|---|
| <what we chose> | <why, and the trade-off> |

## Risks and open points

| Point | Where it is resolved |
|---|---|
| <risk or question> | <part, milestone or page> |

## Sources

1. [<Source>](<url>): <what it supports on this page>.
````

When the page has a reference page, each moved section keeps its heading and a 1–3 line
summary, then `Full reference: [<topic>-reference.md](<topic>-reference.md#<anchor>).`

## Reference page (`<topic>-reference.md`)

````markdown
---
title: <Title of the main page> — reference
description: <The catalogs that the page keeps, in up to 40 words.>
status: <the same as the main page>
updated: <YYYY-MM-DD>
tags: [<area>, <topic>, reference]
related:
  - <area>/<topic>.md
---

# <Title of the main page> — reference

Up: [<topic>.md](<topic>.md). This page keeps the full catalogs; the design, the critical rules
and the decisions stay on the main page.

## <Same heading as the section on the main page>

| ID | Rule | Code |
|---|---|---|
| <PX>1 | <rule> | `<file>` |
````

## Guide (the steps of one task)

````markdown
---
title: Guide — <task>
description: <The steps that the guide gives, in up to 40 words.>
status: implemented
updated: <YYYY-MM-DD>
tags: [guide, <area>]
related:
  - <area>/<page>.md
---

# Guide — <task>

<When to do this, in one or two sentences. The rules are in [<page>.md](<link>).>

## Before you start

- <What must exist or run.>

## <Step group>

1. <A command, with the reason after "because" when it is not obvious.>

   ```sh
   <command>
   ```

2. <How to check that it worked.>
````

A guide gives steps only; the reasons and the rules stay on the explanation page.
