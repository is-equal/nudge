#!/usr/bin/env bash
# Runs every check of the kit: the manifests, the skills and the unit tests.
set -euo pipefail
cd "$(dirname "$0")/.."
python3 scripts/check_manifests.py
python3 scripts/check_skills.py
python3 -m unittest discover -s tests -q
