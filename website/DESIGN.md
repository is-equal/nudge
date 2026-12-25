# The message, the look and the logo of the website

This page says what the website tells people and why it looks as it does. How to change it is in
[README.md](README.md#change-the-look), also the job of each color and the rules of motion. The values of the colors,
the borders and the times are in `src/styles/tokens.css`.

## The message

- **For whom:** a developer or a team that works with coding agents, often with more than one agent tool.
- **What they use today:** an instruction file that they wrote by hand, rules copied between projects, or nothing.
- **The one reason:** plain rules that live in the project. When a copy changes, nudge shows the difference and puts it
  back after an OK.
- **After it:** one set of rules for the three agent tools, skills that write nothing without an OK, and two optional MCP
  servers that check first and can undo.
- **Also in the plugin:** three specialist agents for a website and its brand. They are a secondary message, so the title
  and the opening of the home stay about the rules and the skills.
- **Category:** a small kit of instructions for coding agents. Do not invent a new category.

The pages answer these objections: "my instruction file already works", "will it change my files?", "does it force the
agent?", "does it work with my agent tool?" and "what if I give up?".

## Limits to write beside a claim

- A rule is text, and an agent can ignore it. The MCP servers protect only the calls that go through them, and a shell
  command goes around them. So never write "guarantees", "prevents" or "safe" without its condition.
- Say which agent tools and systems are tested, and which are not.
- Keep the part that says when a person does not need nudge.

| Fact | Where its proof is |
|---|---|
| what the kit does | `../skills/`, `../agents/`, `../templates/rules/`, `../docs/mcp/`, or a run of `nudge` |
| a terminal output | a real run in a test project. You can remove lines, never invent one |
| a name or a number of the kit | a test in `scripts/facts.test.mjs`. Add one for a new fact |

## The look: neobrutalism with a meaning

- The structure shows: thick lines, hard shadows without blur, flat colors, large type and empty space.
- **Each element has one job.** A block is a file of the project, and a block out of its line is a copy that changed. A
  dashed line is the output of a terminal. A hard shadow is something to press, or the box with the message of its part.
- A state always has a word too, and not only a color.
- Do not use fluorescent colors, gradients, tilted cards, loose stars or an icon above each text.
- In dark mode, each border stays visible.
- The home is strong. The pages of the docs stay calm, because people read them for a long time, and their side menu
  stays visible.
- The links to the previous and the next page have half of the row each, also when one is alone.
- If a title and the space already separate two parts, do not add a line.

## The logo

The logo is chosen: a pinball flipper pushes a ball, with the word "nudge" to its right. Do not redraw it or propose
another one, unless the owner asks. Nobody did a trademark search for it.

| File | What it has |
|---|---|
| `src/assets/logo.svg` | the symbol and the word. The word follows the theme of the website |
| `public/favicon.svg`, `public/favicon.ico` | the symbol for small sizes, without the shine on the ball |
| `public/apple-touch-icon.png` | the same symbol on blue, for the home screen of a phone |
| `public/preview.png` | the logo on blue, for a shared link |

Keep these parts as they are:

- The ball touches the tip of the flipper: their outlines join.
- The colors: flipper `#ff5147`, pivot `#ffd84d`, ball `#8fb8ff`, outline and hard shadow `#1a1a1a`, white outer edge.
- The word: plain, bold, lowercase letters from the font Rubik (OFL), on the same ground as the flipper.

nudge has a sister project, dale. The two brands look related, and not the same.
