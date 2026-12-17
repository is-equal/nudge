#!/usr/bin/env python3
"""Check that a restructured page lost no rule.

Run from the repository root:
  python3 <skill>/scripts/check_split.py ORIGINAL NEW [NEW ...]
ORIGINAL is a copy of the page saved before the change (for example from
`git show HEAD:<path>`). Every table row and every list item of ORIGINAL must appear,
word for word, in one of the NEW pages. A line that you changed on purpose (a link that now
points to the reference page) shows up as missing: check it by hand and say why in the report.
Exit code 1 means at least one item is missing.
"""
import argparse
import re
import sys

DIVIDER = re.compile(r'^\|[\s:|-]+\|$')
LIST_ITEM = re.compile(r'^\s*(?:\d+\.|[-*])\s+(.*)')
FENCE = re.compile(r'\s*(`{3,}|~{3,})')


def items(text):
    """Table rows, and list items joined with their continuation lines."""
    out, current, fence = [], None, ''
    for line in text.split('\n'):
        marker = FENCE.match(line)
        if marker and not fence:
            fence = marker.group(1)
        elif marker and marker.group(1) == fence:
            fence = ''
        if fence or marker:
            current = None
            continue
        if line.startswith('|') and not DIVIDER.match(line.strip()):
            out.append(line.strip())
            current = None
            continue
        m = LIST_ITEM.match(line)
        if m:
            current = [m.group(1).strip()]
            out.append(current)
            continue
        if current is not None and line.startswith('  ') and line.strip():
            current.append(line.strip())
            continue
        current = None
    return [x if isinstance(x, str) else ' '.join(x) for x in out]


def main():
    parser = argparse.ArgumentParser(description=__doc__,
                                     formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument('original', help='a copy of the page before the change')
    parser.add_argument('new', nargs='+', help='the pages after the change')
    args = parser.parse_args()
    with open(args.original, encoding='utf-8') as f:
        original = items(f.read())
    found = set()
    for path in args.new:
        with open(path, encoding='utf-8') as f:
            found.update(items(f.read()))
    missing = [o for o in original if o not in found]
    for m in missing:
        print('missing: ' + m[:200])
    print(f'{len(original)} items, {len(missing)} missing', file=sys.stderr)
    return 1 if missing else 0


if __name__ == '__main__':
    sys.exit(main())
