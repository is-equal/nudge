---
trigger: always_on
description: Plain-English rules for code comments, commit messages, developer logs and docs. Short active sentences, one name per thing.
---

# Writing rules

These rules apply to code comments, commit messages, developer log messages and docs, in any
language. The goal is text that a person reads once and understands, and an AI model too. The
project instructions name the language of each kind of text.

These rules apply to new text and to text that you change for a different reason. Do not rewrite
text only to follow these rules, because a rewrite can change the meaning.

## Rules

1. Use short sentences. A sentence has 25 words or fewer.
2. Use the active voice. "The sync worker sends the outbox", not "The outbox is sent by the sync
   worker".
3. Write an instruction as a command. "Run the tests first", not "The tests should be run first".
4. Put one instruction in one sentence, with the condition first. "If the refresh token was already
   used, revoke the whole session chain."
5. Use one name for one thing. Use the name from the code or from the project's glossary.
6. Use common words. Do not use idioms, slang or jokes.
7. State facts in the present tense. Do not write what the code "would" or "should" do. Write what
   it does.
8. Give the reason for a rule that is not obvious. Start the reason with "because".
9. Use a list or a table for three or more items. Number the steps when the order matters.
10. Give the file path for a fact about the code, and an example when it helps.
11. Do not write who decided a rule or when, or the history of a change, because git keeps it.
    Write the rule and its reason. Keep a result that the next person needs, such as a try that
    failed and why.

## What does not follow these rules

- Text that the app user sees: screen text, notification text and error messages in the app. This
  text is translated and lives in the string resources.
- Identifiers, file names and command lines.
- Text that a tool, a compiler or a standard gives.

## Before you write a statement about the code

Read the code that the statement is about. A comment or a doc that says more than the code does is a
defect.
