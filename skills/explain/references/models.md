# Documentation models

Three public models help to explain a system and to understand it. They are ways of thinking,
not formats: they shape what you say and in which order, never where it goes or how the file
looks. The result takes the form that the person or the project uses (an answer, a guide, a
page, an ADR, a README section, an artifact), and the project's own conventions always win.

| Question | Model | Use it to |
|---|---|---|
| What does the reader need? | Diátaxis | say only what serves that need, in the order that fits it |
| At which level am I, and which diagram shows it? | C4 | go from macro to micro, one level at a time |
| What should I ask to understand a system? | arc42 | check an explanation against a list of questions |

## Diátaxis: one need at a time

Find what the reader needs before you write. A text that serves two needs at once is hard to
use, so keep them apart, for example the steps in one place and the reasons in another.

| Need | The reader wants to | The text has | It leaves out |
|---|---|---|---|
| Tutorial | learn by doing, once | one path that works from start to end, each step with its visible result | choices, the reasons, every option |
| How-to guide | do one task they already understand | the goal, the steps in order, the checks | the teaching and the theory |
| Reference | look up a fact | tables of the facts (options, limits, fields, codes), in the order of the thing they describe | steps and opinions |
| Explanation | understand how and why | the parts, the flows, the rules, the decisions, the trade-offs | the step lists of the tasks |

A tutorial fits readers from outside the team, such as the users of a library or a public API.
When a list of facts makes an explanation long, keep it apart and point to it.

## C4: from macro to micro

Explain one level at a time: the whole first, then a part, then the part of the part. Say where
the reader is, and point to the level above and to the details.

| Level | Shows |
|---|---|
| Context | the system, its people and the outside systems |
| Containers | the apps, the services, the stores, and how they talk |
| Components | the parts of one container |
| Code | classes and functions; usually the code itself answers |

Add a supplementary diagram when the question is about something other than structure:

| Diagram | Shows | Use it for |
|---|---|---|
| Dynamic | one flow, with numbered steps across the parts | a request, a sync, a job |
| Deployment | where each container runs: hosts, regions, devices | operations, scaling, incidents |
| State or data | the states of one thing, or the data of one owner | a lifecycle, a schema |

## arc42: what to ask to understand a system

arc42 has 12 sections. Use them as questions, not as headings: ask each one, and say only the
answers that the system has and that the reader needs. A small project may answer three.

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

## Sources

1. Diátaxis, https://diataxis.fr/
2. The C4 model, https://c4model.com/ and its supplementary diagrams, https://c4model.com/diagrams
3. arc42, https://arc42.org/overview
