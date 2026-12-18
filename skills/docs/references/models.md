# Documentation models

The skill draws on four public models. Each answers one question while you write. The
project's own conventions always win; use these to fill the gaps, and use their ideas, not
their vocabulary, when the project names things otherwise.

| Question | Model | Use it to |
|---|---|---|
| What kind of page is this? | Diátaxis | give each page one purpose and the shape that fits it |
| At which level am I, and which diagram shows it? | C4 | go from macro to micro, one diagram per level |
| What must an architecture overview answer? | arc42 | check the overview against a list of questions |
| Where does a decision go? | decision records (ADR) | keep the choice and its reason next to what it affects |

## Diátaxis: one page, one purpose

Classify the page before you write it. A page that mixes kinds is hard to use, so split it.

| Kind | The reader wants to | The page has | It leaves out |
|---|---|---|---|
| Tutorial | learn by doing, once | one path that works from start to end, each step with its visible result | choices, the reasons, every option |
| How-to guide | do one task they already understand | the goal, the steps in order, the checks | the teaching and the theory |
| Reference | look up a fact | tables of the facts (options, limits, fields, codes), in the order of the thing they describe | steps and opinions |
| Explanation | understand how and why | the parts, the flows, the rules, the decisions, the trade-offs | the step lists of the tasks |

Most projects need explanation, reference and how-to pages. Write a tutorial only for readers
from outside the team, such as the users of a library or a public API. When a catalog makes an
explanation page long, move it to a reference page next to it, keep a 1–3 line summary with a
link, and follow [restructure.md](restructure.md).

## C4: from macro to micro

Each explanation page sits at one level. Its first line links to the level above, and it links
down to the pages of its parts.

| Level | Shows | Usual place |
|---|---|---|
| Context | the system, its people and the outside systems | the top page |
| Containers | the apps, the services, the stores, and how they talk | the top page |
| Components | the parts of one container | the first page of an area |
| Code | classes and functions | none: the code itself answers |

Add a supplementary diagram when the question is about something other than structure:

| Diagram | Shows | Use it for |
|---|---|---|
| Dynamic | one flow, with numbered steps across the parts | a request, a sync, a job |
| Deployment | where each container runs: hosts, regions, devices | operations, scaling, incidents |
| State or data | the states of one thing, or the data of one owner | a lifecycle, a schema |

## arc42: what an architecture overview answers

arc42 has 12 sections. Do not copy them as empty headings: ask each question, and write only the
answers the project has. A small project may answer three of them.

| Question | arc42 section |
|---|---|
| What is the system for, and which qualities come first (speed, offline, privacy)? | 1 Introduction and goals, 10 Quality requirements |
| What is imposed (language, cloud, law, an outside API)? | 2 Constraints |
| Who and what is around the system? | 3 Context and scope (C4 context) |
| What are the main ideas of the solution? | 4 Solution strategy |
| What are the parts? | 5 Building block view (C4 containers and components) |
| How do the important flows run? | 6 Runtime view (C4 dynamic) |
| Where does it run? | 7 Deployment view (C4 deployment) |
| Which rules hold across the parts (security, errors, logging, i18n)? | 8 Crosscutting concepts |
| What did we choose, and why? | 9 Architecture decisions |
| What is fragile, and what do we owe? | 11 Risks and technical debt |
| Which words mean something special here? | 12 Glossary |

## Decisions

Record each decision on the page that it affects, in a decisions section: what was chosen, why,
and the trade-off. Remove a decision that a newer one replaces; git keeps the history. Leave out
who decided and when, because git has it. Use separate decision records (ADR files) only when the
project already does.

## Rules that a review cites

A rule that a test or a review cites gets an ID: a prefix of two to four letters that only its
page uses, and a number (`SY3`). An ID is never reused, and a page that cites another page's ID
links to it on the same line.

## Sources

1. Diátaxis, https://diataxis.fr/
2. The C4 model, https://c4model.com/ and its supplementary diagrams, https://c4model.com/diagrams
3. arc42, https://arc42.org/overview
4. Architecture decision records, https://adr.github.io/
