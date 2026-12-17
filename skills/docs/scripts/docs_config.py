"""Find the project's docs folder and read its optional config file.

The config file is `<docs folder>/.nudge-docs.json`. Every key is optional, so a project without
the file gets the kit defaults. The keys are in the skill's references/config.md.
"""
import json
import os
import sys

CONFIG_NAME = '.nudge-docs.json'
CANDIDATES = ('docs', 'doc', 'documentation')


def docs_root(given=None):
    """The given folder, or else the first usual docs folder that exists, or else `docs`.

    The folder is relative to the current folder, because git and glob give relative paths.
    """
    if given:
        return os.path.relpath(given)
    return next((c for c in CANDIDATES if os.path.isdir(c)), 'docs')


def config_path(root):
    return os.path.join(root, CONFIG_NAME)


def section(root, name):
    """One section of the config file as a dict; empty when the file or the section is missing."""
    path = config_path(root)
    if not os.path.isfile(path):
        return {}
    try:
        with open(path, encoding='utf-8') as f:
            return json.load(f).get(name, {})
    except (json.JSONDecodeError, AttributeError) as e:
        sys.exit(f'{path}: not a JSON object: {e}')
