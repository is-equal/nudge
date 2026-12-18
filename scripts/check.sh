#!/usr/bin/env bash
# Runs every check of the kit: the manifests, the version, the skills, and the Go tests of the nudge
# CLI, the MCP servers and the install scripts. It needs only Go 1.27 or later; the tests of
# install.ps1 run when pwsh is installed.
set -euo pipefail
cd "$(dirname "$0")/.."
go run ./scripts/check manifests
go run ./scripts/check version
go run ./scripts/check skills
unformatted="$(gofmt -l .)"
if [ -n "$unformatted" ]; then
  echo "gofmt would change: $unformatted" >&2
  exit 1
fi
go vet ./...
go test ./...
