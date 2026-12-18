"""Find the project's docs folder."""
import os

CANDIDATES = ('docs', 'doc', 'documentation')


def docs_root(given=None):
    """The given folder, or else the first usual docs folder that exists, or else `docs`.

    The folder is relative to the current folder, because git and glob give relative paths.
    """
    if given:
        return os.path.relpath(given)
    return next((c for c in CANDIDATES if os.path.isdir(c)), 'docs')
