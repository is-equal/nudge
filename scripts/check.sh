#!/usr/bin/env bash
# Runs every check of the kit: the manifests, the skills, the unit tests and the MCP servers.
set -euo pipefail
cd "$(dirname "$0")/.."
python3 scripts/check_manifests.py
python3 scripts/check_skills.py
python3 -m unittest discover -s tests -q
# The MCP servers are Go; their check needs Go 1.25 or later.
(cd mcp && go vet ./... && go test ./...)
