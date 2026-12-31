# PROJECT_NAME: instructions for coding agents

<!-- nudge:begin when-to-ask v2 -->
## When to decide and when to ask

Decide, record and report (do not stop to ask):
- Small open points with no written rule: names, error codes, small gaps. A point is small if
  it changes nothing that a doc or a test promises, and one commit undoes it. Search the rules
  first. Choose by security and common practice, record the decision as a rule, with its
  reason, in the file that owns the subject, and list it in your report.

Ask the owner first:
- When a request breaks a written rule: go on as asked, change the request, or change the rule.
- When two rules conflict and the Conventions section gives no order: show both and suggest a
  fix. If it gives one, follow it and report the conflict.
- Cost, secrets, and an action that is hard to undo: a push, a deploy, a deletion of data, and
  the actions that the Conventions section names.

A subagent that would need to ask reports the question instead.
Record each answer of the owner in the one file that owns the rule. A note of your own memory
points to that rule and keeps only its reason; it never says the rule again, because a copy goes
out of date.
<!-- nudge:end when-to-ask -->

## Project

<!-- What the project is, its main parts and folders, and where its docs start. Use facts from
the README and the manifests. End the section with the line that names the agent tools of the
project, for example "Agent tools: Claude Code, Codex, Antigravity." -->

## Rule files

Read the rule file of a file before you change it. The `paths:` frontmatter of a rule file names
the same files, for the tools that read it.

| Files | Rule file |
|---|---|
| All code | [principles.md](.agents/rules/principles.md) |
| Code comments, commit messages, developer logs, docs | [writing.md](.agents/rules/writing.md) |
| Tests | [testing.md](.agents/rules/testing.md) |
| All work: code, secrets, agent actions | [security.md](.agents/rules/security.md) |
| Dependencies: manifests, lock files, CI files | [dependencies.md](.agents/rules/dependencies.md) |
| `AGENTS.md`, `CLAUDE.md`, `GEMINI.md`, `.agents/**`, `.claude/**` | [agent-instructions.md](.agents/rules/agent-instructions.md) |

## Checks

<!-- The commands that exist in the project, for each part: format, lint, test, build. Name
only commands found in the project files or given by the owner. -->

## Conventions

<!-- The language of docs, code and commits; the commit style; the actions that need the
owner's approval, for example a push, a deploy or a new dependency; the order of the rules when
two conflict, if the project has one. -->

<!-- nudge:begin handoff v1 -->
## Handoff

Read `HANDOFF.md` when you start, if it exists. Update it at the end of each task and before
each commit, in the form of the rule file `agent-instructions.md`, section "HANDOFF.md".
<!-- nudge:end handoff -->
