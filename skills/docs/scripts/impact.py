#!/usr/bin/env python3
"""Find the doc pages and diagrams that a change touches, and highlight the diagrams.

Run from the repository root:
  python3 <skill>/scripts/impact.py --out DIR [--docs DIR] \
      [--diff RANGE] [--files F ...] [--terms T ...]
--diff takes a git range (main..HEAD, HEAD~1) or 'worktree' for the uncommitted changes.
--files names changed files. --terms names parts of a change that only has a description
(code names or diagram labels, for example SyncEngine "push limit"). The script derives terms
from the changed files (file name, class name, package folder), searches the docs and the SVG
text, and writes to DIR:
  1. a copy of each touched SVG with a frame in the accent color around each matched box and the
     matched arrow labels in that color, plus a PNG render when rsvg-convert exists; add a touched
     arrow line by hand, with the highlight snippet of references/svg-snippets.md;
  2. impact.md: the pages, the matched terms, the rule IDs of the critical-rules section that name
     a term, and a table to fill in.
--generic adds names that half of the docs use (the product name, a module), so they are no
match; --rules-heading and --accent set the critical-rules heading and the highlight color.
The matches are a starting point: read each page and diagram before you trust them.
"""
import argparse
import glob
import os
import re
import shutil
import subprocess
import sys
import xml.etree.ElementTree as ET

import docs_folder

NS = '{http://www.w3.org/2000/svg}'
ACCENT = '#C2255C'
RULES_HEADING = 'Critical rules'
SKIP_FILES = re.compile(r'(\.lock|lockfile|package-lock\.json|\.png|\.webp|\.jar)$')
# Folder and file names that half of any project's docs use; --generic adds the project's own.
GENERIC = {'main', 'index', 'test', 'tests', 'src', 'kotlin', 'internal', 'java', 'res', 'app',
           'android', 'ios', 'api', 'web', 'docs', 'values', 'drawable', 'readme', 'overview',
           'build', 'gradle', 'lib', 'shared', 'pages', 'cmd', 'handler', 'service', 'repository',
           'routes', 'store', 'model', 'models', 'types', 'config', 'errors', 'utils', 'module',
           'screen', 'strings', 'components', 'common', 'core', 'pkg'}


def git_paths(cmd):
    result = subprocess.run(cmd, capture_output=True, text=True)
    if result.returncode:
        sys.exit(f'impact.py: {" ".join(cmd)} failed: {result.stderr.strip()}')
    return result.stdout.split('\0')


def changed_files(diff):
    """The changed paths; -uall lists each file of a new folder, -z keeps spaces in names."""
    if diff != 'worktree':
        return [p for p in git_paths(['git', 'diff', '--name-only', '-z', diff]) if p]
    entries, files = git_paths(['git', 'status', '--porcelain', '-z', '-uall']), []
    while entries:
        entry = entries.pop(0)
        if entry:
            files.append(entry[3:])
        if entry[:1] in 'RC' and entry[:1].strip():
            entries.pop(0)  # a rename or copy is followed by its old path
    return files


def terms_of(path, generic):
    """Names that a doc or a diagram uses for a changed file."""
    name = os.path.basename(path)
    stem = name.split('.')[0]
    parent = os.path.basename(os.path.dirname(path))
    found = {path, f'{parent}/{name}'}
    if stem.lower() not in generic:
        found.add(name)
    # A short lower-case stem like 'push' or 'main' matches half of the docs.
    if stem.lower() not in generic and (len(stem) > 5 or stem != stem.lower()):
        found.add(stem)
        found.add(re.sub(r'(_test|Test|\.test)$', '', stem))
    if parent.lower() not in generic and len(parent) > 3:
        found.add(parent + '/')
    return {t for t in found if t}


def matches(text, terms):
    low = text.lower()
    return sorted(t for t in terms if t.lower() in low)


def critical_rules(page_text, terms, heading):
    """IDs of the rows of the critical-rules table that name a term."""
    section = re.search(rf'^## {re.escape(heading)}\n(.*?)(?=^## |\Z)', page_text, re.S | re.M)
    if not section:
        return []
    rows = re.findall(r'^\|\s*\*{0,2}([A-Z]{1,4}\d+)\*{0,2}\s*\|(.*)$', section.group(1), re.M)
    return [rule_id for rule_id, text in rows if matches(text, terms)]


def placed(root):
    """Every element with its translate offset, because a group can move its children."""
    stack = [(root, 0.0, 0.0, None)]
    while stack:
        el, dx, dy, stroke = stack.pop()
        move = re.match(r'\s*translate\(\s*(-?[\d.]+)[\s,]*(-?[\d.]*)\s*\)',
                        el.get('transform', ''))
        if move:
            dx, dy = dx + float(move.group(1)), dy + float(move.group(2) or 0)
        stroke = el.get('stroke', stroke)
        yield el, dx, dy, stroke
        stack.extend((child, dx, dy, stroke) for child in el)


def box_of(x, y, rects):
    around = [r for r in rects if r[0] <= x <= r[2] and r[1] <= y <= r[3]]
    return min(around, key=lambda r: (r[2] - r[0]) * (r[3] - r[1]), default=None)


def highlight(svg_path, terms, out_dir, accent):
    """Copy an SVG with the boxes and labels that name a term in the accent color."""
    ET.register_namespace('', NS[1:-1])
    tree = ET.parse(svg_path)
    root = tree.getroot()
    elements = list(placed(root))
    rects = []
    for r, dx, dy, stroke in elements:
        # A rect without a stroke is the background or a mask behind a title, not a box.
        if r.tag != NS + 'rect' or stroke in (None, 'none'):
            continue
        x, y = float(r.get('x', 0)) + dx, float(r.get('y', 0)) + dy
        w, h = float(r.get('width', 0)), float(r.get('height', 0))
        if float(r.get('rx', 0) or 0) < 14:
            rects.append((x, y, x + w, y + h))
    hits, overlays = [], []
    for t, dx, dy, _ in elements:
        if t.tag != NS + 'text':
            continue
        label = ''.join(t.itertext())
        if not matches(label, terms):
            continue
        hits.append(label)
        box = box_of(float(t.get('x', 0)) + dx, float(t.get('y', 0)) + dy, rects)
        if box:
            overlays.append(box)
        else:
            t.set('fill', accent)
            t.set('font-weight', '700')
    for x0, y0, x1, y1 in set(overlays):
        ET.SubElement(root, NS + 'rect', {
            'x': str(x0 - 4), 'y': str(y0 - 4),
            'width': str(x1 - x0 + 8), 'height': str(y1 - y0 + 8),
            'rx': '12', 'fill': 'none', 'stroke': accent, 'stroke-width': '3'})
    if not hits:
        return []
    target = os.path.join(out_dir, svg_path.replace('/', '__'))
    tree.write(target, encoding='unicode')
    if shutil.which('rsvg-convert'):
        subprocess.run(['rsvg-convert', '-z', '1', target, '-o', target[:-4] + '.png'], check=False)
    return hits


def main():
    parser = argparse.ArgumentParser(description=__doc__,
                                     formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument('--out', required=True, help='output folder, outside the repository')
    parser.add_argument('--docs', help='the docs folder (default: docs, doc or documentation)')
    parser.add_argument('--diff', help="git range, or 'worktree'")
    parser.add_argument('--files', nargs='*', default=[])
    parser.add_argument('--terms', nargs='*', default=[])
    parser.add_argument('--generic', nargs='+', default=[], metavar='TERM',
                        help="names that half of the project's docs use, so they are no match")
    parser.add_argument('--rules-heading', default=RULES_HEADING,
                        help='the heading of the critical-rules section (default: %(default)s)')
    parser.add_argument('--accent', default=ACCENT,
                        help='the highlight color (default: %(default)s)')
    args = parser.parse_args()
    docs = docs_folder.docs_root(args.docs)
    generic = GENERIC | {t.lower() for t in args.generic}
    heading, accent = args.rules_heading, args.accent
    files = list(args.files) + (changed_files(args.diff) if args.diff else [])
    files = [f for f in files if not SKIP_FILES.search(f)]
    terms = set(args.terms)
    for f in files:
        if not f.startswith(docs + '/'):
            terms |= terms_of(f, generic)
    if not terms:
        parser.error('no term: the change has no file outside the docs folder; give --terms'
                     if files or args.diff else 'give --diff, --files or --terms')
    out_dir = os.path.relpath(args.out)
    if not out_dir.startswith('..') and (out_dir == docs or out_dir.startswith(docs + os.sep)):
        parser.error('--out must be outside the docs folder, because the copies would match')
    os.makedirs(args.out, exist_ok=True)

    page_rows, svg_rows = [], []
    for page in sorted(glob.glob(f'{docs}/**/*.md', recursive=True)):
        with open(page, encoding='utf-8') as fh:
            text = fh.read()
        found = matches(text, terms)
        if found:
            page_rows.append((page, found, critical_rules(text, terms, heading)))
    for svg in sorted(glob.glob(f'{docs}/**/*.svg', recursive=True)):
        hits = highlight(svg, terms, args.out, accent)
        if hits:
            svg_rows.append((svg, hits))

    report = os.path.join(args.out, 'impact.md')
    with open(report, 'w', encoding='utf-8') as out:
        changed = ', '.join(f'`{f}`' for f in files) or '—'
        out.write(f'# Impact\n\nChanged files: {changed}\n\n')
        out.write('| Page | Terms found | Critical rules that name a term |\n|---|---|---|\n')
        for page, found, rules in page_rows:
            mark = ' (changed)' if page in files else ''
            out.write(f'| `{page}`{mark} | {", ".join(found[:6])} | {", ".join(rules) or "—"} |\n')
        out.write('\n| Diagram | Highlighted boxes and labels |\n|---|---|\n')
        for svg, hits in svg_rows:
            out.write(f'| `{svg}` | {", ".join(sorted(set(hits))[:8])} |\n')
        out.write('\n## To fill in\n\n'
                  '| Part | What changes | Rules at risk | Pages to update |\n'
                  '|---|---|---|---|\n|  |  |  |  |\n')
    print(f'{len(page_rows)} pages, {len(svg_rows)} diagrams; report: {report}')
    return 0


if __name__ == '__main__':
    sys.exit(main())
