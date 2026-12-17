#!/usr/bin/env python3
"""Count the words of doc pages: prose, tables and the whole body.

Run from the repository root:
  python3 <skill>/scripts/count_words.py [--docs DIR] [--over N] [PAGE or FOLDER ...]
A folder means every .md page under it; without arguments it counts the whole docs folder.
Prose is the text outside the frontmatter, headings, tables, code blocks, image alt text and the
source sections. The section "count_words" of <docs>/.nudge-docs.json names the source sections
of the project's language (references/config.md). The project's docs conventions set the prose
budget; --over N lists only the pages with more prose than N.
"""
import argparse
import glob
import os
import re
import sys

import docs_config

SOURCE_SECTIONS = ['Sources', 'References', 'Further reading']
FENCE = re.compile(r'\s*(`{3,}|~{3,})')


def body_lines(text):
    lines = text.split('\n')
    if lines and lines[0] == '---' and '---' in lines[1:]:
        lines = lines[lines.index('---', 1) + 1:]
    return lines


def words(line):
    return len([w for w in line.replace('|', ' ').split() if not re.fullmatch(r':?-+:?', w)])


def count(path, source_sections):
    with open(path, encoding='utf-8') as f:
        lines = body_lines(f.read())
    prose = table = total = 0
    fence, image, sources = '', False, False
    for line in lines:
        total += words(line)
        marker = FENCE.match(line)
        if marker and not fence:
            fence = marker.group(1)
            continue
        if marker and marker.group(1) == fence:
            fence = ''
            continue
        if line.startswith('## '):
            sources = line.startswith(source_sections)
        if fence or sources or line.startswith('#'):
            continue
        if line.startswith('!['):
            image = True
        if image:
            image = not re.search(r'\)\s*$', line)
            continue
        if line.lstrip().startswith('|'):
            table += words(line)
        else:
            prose += words(line)
    return prose, table, total


def main():
    parser = argparse.ArgumentParser(description=__doc__,
                                     formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument('pages', nargs='*', help='pages or folders')
    parser.add_argument('--docs', help='the docs folder (default: docs, doc or documentation)')
    parser.add_argument('--over', type=int, default=None,
                        help='list only pages with more prose words')
    args = parser.parse_args()
    docs = docs_config.docs_root(args.docs)
    names = docs_config.section(docs, 'count_words').get('source_sections', SOURCE_SECTIONS)
    sources = tuple('## ' + n for n in names)
    pages = []
    for arg in args.pages or [docs]:
        found = sorted(glob.glob(os.path.join(arg, '**', '*.md'), recursive=True))
        pages += found if os.path.isdir(arg) else [arg]
    rows = [(p, *count(p, sources)) for p in pages]
    if args.over is not None:
        rows = [r for r in rows if r[1] > args.over]
    print(f'{"prose":>6} {"table":>6} {"total":>6}  page')
    for page, prose, table, total in sorted(rows, key=lambda r: -r[1]):
        print(f'{prose:6} {table:6} {total:6}  {page}')
    return 0


if __name__ == '__main__':
    sys.exit(main())
