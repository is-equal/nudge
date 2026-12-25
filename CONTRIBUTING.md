# Contributing to nudge

Thank you for your help. This page is the short version: [AGENTS.md](AGENTS.md) has the rules of the
repository, for people and for agents, and [README.md](README.md) says where each thing is.

## Before you start

- For a small fix, open a pull request.
- For a new skill, agent, rule or agent tool, or a change in what the kit does, open an issue first. The
  kit is small on purpose, and an agent tool comes in only when the owner uses it.

## Check your change

| You changed | You need | Run |
|---|---|---|
| anything | Go 1.27 or later | `bash scripts/check.sh` |
| `website/`, `docs/mcp/`, `agents/`, `skills/` or `templates/rules/` | the Node of `website/.nvmrc` | `npm ci --ignore-scripts` and `npm run check`, in `website/` |

The tests of `install.ps1` run only when `pwsh` is installed. The pull request runs them too.

[website/README.md](website/README.md) says how to write a page in the three languages.

## Commits

- Write `type: subject`, as in Conventional Commits, for example `fix: keep the order of the rules`.
- Write only the subject line, with no body and no trailer such as `Co-authored-by`.
- Sign each commit.
- Rebase on `main`. Do not make a merge commit.

The type decides the release: `feat` raises the minor version, and `fix` and `perf` the patch. A
change only to the website or the docs is `docs`, `build` or `ci`. Never change a version by hand,
because the release workflow writes it.

## License

nudge has the [MIT license](LICENSE), and your contribution has the same one.
