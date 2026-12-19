# nudge: instructions for coding agents

This repository is the nudge kit itself. Read `README.md` for its layout.

## Commits

- Write each commit as Conventional Commits: `type: subject`, for example `feat: add the docs skill`.
- Write the subject line only, with no body, because the subject must say the whole change.
- Add no `Co-authored-by` line and no other trailer.
- Keep the history linear: integrate with `git rebase` or a fast-forward merge
  (`git merge --ff-only`), and pull with `git pull --rebase`. Never make a merge commit.
- Never squash a published commit, because each one is a reviewed step. Before the first push of a
  commit, fold a fix of it into it, so the published history shows the final change.
- Set the repository config once: `git config pull.rebase true` and `git config merge.ff only`.
- Sign every commit. Never push; the owner pushes.

## Agent tools

- To add an agent tool to the kit, add one section to `skills/setup/references/tools.md` and its
  files to `toolFiles` in `internal/skills/doctor/doctor.go`. Add a tool only when the owner uses
  it.

## Releases

- Raise `version` in every plugin manifest, `plugins/` included, for each release, because Claude
  Code keeps each user on its cached copy until the version changes. Raise it in the commit that
  calls for it: `feat` raises the minor, `fix` and `perf` the patch (`go run ./scripts/check
  version`). `go run ./scripts/check manifests` keeps the manifests equal, and the release
  workflow publishes the version once.
- The `--expect-version` of an MCP plugin is the lowest server version that the plugin needs.
  Raise it, in the plugin's three MCP files, only in the commit where the plugin starts to need a
  newer server, so a release that changes no server never asks anyone to update.

## Checks

Run `bash scripts/check.sh` before a commit. It must pass.
