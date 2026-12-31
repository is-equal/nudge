---
paths:
  - "AGENTS.md"
  - "CLAUDE.md"
  - "GEMINI.md"
  - ".agents/**"
  - ".claude/**"
trigger: model_decision
description: Where agent instructions live and how to write AGENTS.md, rule files, skills and HANDOFF.md. Apply when you change them.
---

# Agent instructions

These rules apply when you write or change instructions for coding agents: `AGENTS.md`, rule
files and skills.

## Where an instruction lives

| If it applies to | Put it in | Example |
|---|---|---|
| any project and any technology | a generic rule | "Use a guard clause." |
| one language or file type | a specialized rule, scoped with `paths:` | "In Go, wrap an error with context." |
| only this project | the project's instruction file (`AGENTS.md`, or `CLAUDE.md` in a Claude-only project) | "The auth module owns the roles." |
| a procedure that repeats | a skill | "How to cut a release." |
| a detail of one part of the system | the doc of that part | "The refresh token rotates on each use." |

Keep rules in `.agents/rules/` and skills in `.agents/skills/`. If a tool reads another folder,
give it a link to these files, never a copy, because a copy goes out of date. A project that uses
only Claude Code keeps them in `.claude/rules/` and `.claude/skills/` instead, with no links.

Start each rule file with frontmatter: `paths:` for the files that it covers, `trigger:`
(`model_decision`, or `always_on` for a rule without `paths:`) and a one-line `description`,
because some tools drop a rule without them.

Keep each rule in one file; other files link to it. Before you add a rule, search the existing
ones. If one covers it, improve that one. If two rules disagree and the
instruction file gives no order, ask the owner which one holds.

## A new specialized rule

Ask the person where its content comes from, because the choice is theirs:

1. the official guides of the technology, each rule citing its page;
2. common market practice, each item marked as a suggestion with its reason;
3. the person's own rules.

The sources can be mixed. The person's own rule wins over a suggestion.

## How to write an instruction

1. Write one imperative sentence with its scope and its reason ("because ...").
2. Keep shared files (`AGENTS.md`, rules, skills) free of features that only one tool has. Put a
   tool-only setting in that tool's own file, and put enforcement in tool settings, not in text.
3. Remove what the new instruction makes useless.
4. Keep generic rules free of project facts, and keep the instruction file short.
5. Name the actions or the things that the instruction covers. If it must name a category, such
   as "small" or "hard to undo", give the test or the examples of the category, because each
   agent draws its own line.

## How to write a skill

1. A generic skill finds out how the project works and follows it. It never requires a folder,
   a file name or a tool, because each project has its own layout.
2. Name things, not paths: "the project's docs folder", not `docs/architecture/`. If the
   project lacks the thing, suggest a default and ask before you create it.
3. A skill sets a structure only when that is its one job, for example "start a Go project".
4. Say what to do, why, and how to know it worked, in plain text. Do not depend on one tool's
   features or one model's behavior, because tools and models change.
5. Change only the project's files, and show the change before you write it. Never change global
   or machine settings (git config, home folder, shell profile), because they reach every
   project and the person may not want that.

## HANDOFF.md

`HANDOFF.md` at the project root says where the work stopped, so the next session can go on. It
has only these sections:

```markdown
# Handoff

## Now
- The work in progress and where it stopped.

## Waiting for the owner
- Open questions and approvals, or the file that has them.

## Next
1. The next step, in order.
```

- Rewrite an outdated line instead of adding one. When a task ends, remove its line, so the file
  fits one screen.
- Leave out history, commit lists, roadmaps and lasting decisions, because git, the plan and the
  docs keep them.
- Leave out secrets, tokens and personal data.
- Keep `HANDOFF.md` in the project's `.gitignore`, because it is local state, not project content.
