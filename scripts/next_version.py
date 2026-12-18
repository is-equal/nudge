"""Decides the next release version from the Conventional Commits since the last tag.

Usage: python3 scripts/next_version.py [--notes FILE]

Prints the next version, such as 0.2.0, or nothing when no commit since the last tag needs a
release. With --notes it also writes the release notes, one line per releasable commit.

The rules follow Semantic Versioning and Conventional Commits:
- a type with "!" (for example "feat!: ...") or a BREAKING CHANGE footer raises the major;
  before 1.0.0 it raises the minor instead, as SemVer allows any change in 0.x;
- feat raises the minor;
- fix and perf raise the patch;
- every other type (chore, docs, test, refactor, ci, build, style) makes no release.
"""

import argparse
import re
import subprocess
import sys

HEADER = re.compile(r'^(?P<type>[a-z]+)(?:\([^)]*\))?(?P<bang>!)?: (?P<subject>.+)$')
PATCH_TYPES = {'fix', 'perf'}
TAG_PATTERN = 'v[0-9]*.[0-9]*.[0-9]*'


def classify(message):
    """Returns 'major', 'minor', 'patch' or None for one commit message."""
    lines = message.strip().splitlines()
    match = HEADER.match(lines[0]) if lines else None
    if not match:
        return None
    if match['bang'] or any(line.startswith(('BREAKING CHANGE:', 'BREAKING-CHANGE:')) for line in lines[1:]):
        return 'major'
    if match['type'] == 'feat':
        return 'minor'
    if match['type'] in PATCH_TYPES:
        return 'patch'
    return None


def bump(version, level):
    major, minor, patch = (int(part) for part in version.split('.'))
    if level == 'major' and major == 0:
        level = 'minor'
    if level == 'major':
        return f'{major + 1}.0.0'
    if level == 'minor':
        return f'{major}.{minor + 1}.0'
    return f'{major}.{minor}.{patch + 1}'


def next_version(last, messages):
    """Returns the version after last for these commit messages, or None for no release."""
    levels = {classify(message) for message in messages} - {None}
    for level in ('major', 'minor', 'patch'):
        if level in levels:
            return bump(last, level)
    return None


def notes(messages):
    """Returns the release notes: the subject of each releasable commit, newest first."""
    lines = []
    for message in messages:
        if classify(message):
            lines.append('- ' + message.strip().splitlines()[0])
    return '\n'.join(lines) + '\n'


def git(*args):
    return subprocess.run(['git', *args], capture_output=True, text=True, check=False)


def last_tag():
    out = git('describe', '--tags', '--abbrev=0', '--match', TAG_PATTERN)
    return out.stdout.strip() if out.returncode == 0 else None


def messages_since(tag):
    revision_range = f'{tag}..HEAD' if tag else 'HEAD'
    out = git('log', '--format=%B%x00', revision_range)
    if out.returncode != 0:
        sys.exit(f'git log failed: {out.stderr.strip()}')
    return [message for message in out.stdout.split('\0') if message.strip()]


def main():
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument('--notes', help='write the release notes to this file')
    args = parser.parse_args()
    tag = last_tag()
    messages = messages_since(tag)
    version = next_version(tag[1:] if tag else '0.0.0', messages)
    if version is None:
        return
    if args.notes:
        with open(args.notes, 'w', encoding='utf-8') as out:
            out.write(notes(messages))
    print(version)


if __name__ == '__main__':
    main()
