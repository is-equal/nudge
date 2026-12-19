#!/usr/bin/env bash
# Commits the manifests that `go run ./scripts/check version --write` changed, as the release
# workflow's commit "chore: release vVERSION", on top of the commit the workflow checked.
# Usage: scripts/commit_release.sh VERSION
# Needs GH_TOKEN, GITHUB_REPOSITORY and GITHUB_SHA, as GitHub Actions sets them. It commits
# through the GitHub API, so GitHub signs the commit, and a commit made with the workflow's token
# starts no new workflow run. It prints the new commit, or nothing when main has moved on: the
# run of the newer push then releases everything.
set -euo pipefail
cd "$(dirname "$0")/.."

version="${1:?usage: scripts/commit_release.sh VERSION}"
branch=main

main_head() { gh api "repos/$GITHUB_REPOSITORY/git/ref/heads/$branch" --jq .object.sha; }

if [ "$(main_head)" != "$GITHUB_SHA" ]; then
  echo "main has moved past $GITHUB_SHA; the newer run releases it" >&2
  exit 0
fi

files="$(git diff --name-only)"
[ -n "$files" ] || { echo "no manifest changed" >&2; exit 1; }

additions="$(for f in $files; do
  jq -n --arg path "$f" --arg contents "$(base64 -w0 < "$f")" '{path: $path, contents: $contents}'
done | jq -s .)"

body="$(jq -n \
  --arg repo "$GITHUB_REPOSITORY" --arg branch "$branch" --arg head "$GITHUB_SHA" \
  --arg headline "chore: release v$version" --argjson additions "$additions" \
  '{query: "mutation($input: CreateCommitOnBranchInput!) { createCommitOnBranch(input: $input) { commit { oid } } }",
    variables: {input: {
      branch: {repositoryNameWithOwner: $repo, branchName: $branch},
      expectedHeadOid: $head,
      message: {headline: $headline},
      fileChanges: {additions: $additions}}}}')"

if ! out="$(gh api graphql --input - <<< "$body" --jq .data.createCommitOnBranch.commit.oid 2>&1)"; then
  if [ "$(main_head)" != "$GITHUB_SHA" ]; then
    echo "main moved during the release; the newer run releases it" >&2
    exit 0
  fi
  echo "the release commit failed: $out" >&2
  exit 1
fi
echo "$out"
