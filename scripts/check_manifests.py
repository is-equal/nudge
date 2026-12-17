"""Fails when the plugin manifests disagree on name, version or description.

Each agent tool reads its own manifest, so the same facts live in several files.
Run from the repository root: python3 scripts/check_manifests.py
"""
import json
import sys

MANIFESTS = ["plugin.json", ".claude-plugin/plugin.json"]
FIELDS = ["name", "version", "description"]


def main() -> int:
    data = {path: json.load(open(path, encoding="utf-8")) for path in MANIFESTS}
    errors = []
    for field in FIELDS:
        values = {path: manifest.get(field) for path, manifest in data.items()}
        if len(set(values.values())) > 1:
            errors.append(f"{field} differs: {values}")
    marketplaces = [".claude-plugin/marketplace.json", ".agents/plugins/marketplace.json"]
    name = data["plugin.json"]["name"]
    for path in marketplaces:
        entries = json.load(open(path, encoding="utf-8"))["plugins"]
        if name not in [entry["name"] for entry in entries]:
            errors.append(f"{path} does not list the plugin {name}")
    for error in errors:
        print(error)
    return 1 if errors else 0


if __name__ == "__main__":
    sys.exit(main())
