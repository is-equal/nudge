#!/usr/bin/env python3
"""Check links and anchors to the docs from the docs, code comments and agent files.

Run from the repository root: python3 <skill>/scripts/check_links.py [--docs DIR]
It checks Markdown links, bare paths to .md and .svg files, #anchors, and quoted section names
(a path, then 'section "Name"'). It reads the files that git tracks or does not ignore.
The section "links" of <docs>/.nudge-docs.json adds the project's exceptions (references/config.md):
a broken reference in a "known" file is listed apart, for example a comment in a file that must
never change. Exit code 1 means a broken link that is not known.
"""
import argparse
import fnmatch
import os
import re
import subprocess
import sys
import unicodedata
from urllib.parse import unquote

import docs_config

# Text files that can hold a reference to a doc: docs, code, config and build files.
CHECKED = re.compile(
    r'\.(md|markdown|mdx|rst|adoc|txt|go|kt|kts|java|scala|groovy|gradle|swift|m|mm|c|h|cc|cpp'
    r'|hpp|cs|fs|vb|rs|zig|py|rb|php|pl|lua|r|dart|ex|exs|erl|hs|clj|js|mjs|cjs|jsx|ts|tsx|vue'
    r'|svelte|html|css|scss|sh|bash|zsh|ps1|sql|proto|graphql|tf|hcl|toml|yaml|yml|json|xml'
    r'|properties|ini|cfg|conf|env|example)$|(^|/)(Dockerfile|Makefile|Containerfile)[^/]*$')
MD_LINK = re.compile(r'\]\(([^)\s]+)\)')
FENCE = re.compile(r'\s*(`{3,}|~{3,})')


def bare_path_pattern(section_words):
    """A path to a .md or .svg file, an optional #anchor and an optional quoted section name.

    The section name follows a section word (`page.md section "Name"`) or a comma after a path
    that is not in quotes (`page.md, "Name"`), because a quoted path and a quoted string in code
    are often two arguments, as in open("page.md", "r").
    """
    words = '|'.join(re.escape(w) for w in section_words)
    return re.compile(
        r'(?<![A-Za-z0-9_./\-])([A-Za-z0-9_.\-]+(?:/[A-Za-z0-9_.\-]+)*\.(?:md|svg))'
        r'(#[^\s)\]`"\',;]+)?'
        rf'(?:(?:[`\'"]?\)?[,;]?\s*(?:{words})\s+|`?\)?[,;]\s*)["“]([^"”]+)["”])?')


class Config:
    def __init__(self, root):
        links = docs_config.section(root, 'links')
        self.root = root
        self.skip = tuple(links.get('skip', [])) + (docs_config.config_path(root),)
        self.placeholders = set(links.get('placeholders', []))
        self.not_yet = set(links.get('not_yet', []))
        self.ignored_names = {n.lower() for n in links.get('ignored_names', [])}
        self.known = links.get('known', [])
        self.roots = [os.path.relpath(r) for r in links.get('roots', [root])]
        self.name_dirs = tuple(os.path.relpath(d) + '/' for d in links.get('names', [root]))
        self.bare_path = bare_path_pattern(links.get('section_words', ['section']))

    def known_reason(self, path, line):
        """The reason of the first "known" entry that covers this line, or None."""
        for k in self.known:
            if fnmatch.fnmatch(path, k['files']) and k.get('lines', '') in line:
                return k.get('why', k['files'])
        return None


def repo_files(skip):
    result = subprocess.run(['git', 'ls-files', '-co', '--exclude-standard'],
                            capture_output=True, text=True)
    if result.returncode:
        sys.exit('check_links.py: run it from the root of a git repository')
    out = result.stdout.split('\n')
    return [f for f in out if f and os.path.isfile(f) and not f.startswith(skip)]


def slug(heading):
    """GitHub's anchor for a heading: lower case, spaces to '-', punctuation removed."""
    text = re.sub(r'<[^>]+>', '', heading.strip().lower()).replace('`', '')
    return ''.join('-' if ch == ' ' else ch for ch in text
                   if ch in ' -_' or unicodedata.category(ch)[0] in 'LN')


_headings = {}


def headings(path):
    """Return (anchors, lower-case titles) of a Markdown file."""
    if path in _headings:
        return _headings[path]
    anchors, titles, seen, fence, previous = set(), set(), {}, '', ''
    with open(path, encoding='utf-8') as f:
        lines = f.read().split('\n')
    for line in lines:
        marker = FENCE.match(line)
        if marker and not fence:
            fence = marker.group(1)
        elif marker and marker.group(1) == fence:
            fence = ''
        if fence or marker:
            previous = ''
            continue
        atx = re.match(r'^(#{1,6})\s+(.*?)\s*#*\s*$', line)
        # A setext heading is a text line with a line of = or - under it.
        setext = re.match(r'^\s{0,3}(=+|-+)\s*$', line) and previous.strip() \
            and not previous.lstrip().startswith(('-', '*', '|', '>'))
        title = atx.group(2) if atx else previous.strip() if setext else None
        if title:
            titles.add(title.replace('`', '').strip().lower())
            s = slug(title)
            seen[s] = seen.get(s, -1) + 1
            anchors.add(s if seen[s] == 0 else f'{s}-{seen[s]}')
        anchors.update(re.findall(r'<a (?:id|name)="([^"]+)"', line))
        previous = line
    _headings[path] = (anchors, titles)
    return _headings[path]


def resolve(path, base, by_name, docs, roots):
    """The files that a bare path can mean; more than one when only the name is given."""
    for cand in [path, os.path.normpath(os.path.join(base, path))] + \
            [os.path.join(r, path) for r in roots]:
        if os.path.exists(cand):
            return [cand]
    if '/' not in path:
        return by_name.get(path, [])
    return [d for d in docs if d.endswith('/' + path)]


def section_found(section, target):
    name = section.replace('`', '').strip().lower()
    return any(t == name or t.startswith(name + ' (') for t in headings(target)[1])


def check_markdown_links(f, line, base, cfg):
    for m in MD_LINK.finditer(line):
        url = m.group(1)
        if re.match(r'^[a-z]+:', url) or '<' in url or url in cfg.placeholders:
            continue
        path, _, anchor = url.partition('#')
        target = os.path.normpath(os.path.join(base, path)) if path else f
        if not os.path.exists(target):
            yield url, 'missing file'
        elif anchor and target.endswith('.md') and unquote(anchor) not in headings(target)[0]:
            yield url, 'missing anchor'


def check_bare_paths(line, base, by_name, docs, cfg):
    for m in cfg.bare_path.finditer(line):
        path, anchor, section = m.groups()
        around = line[max(0, m.start(1) - 2):m.start(1)] + line[m.end(1):m.end(1) + 2]
        skip = path in cfg.placeholders | cfg.not_yet or '*' in path or '<' in path
        if skip or '](' in around or around[1:2] == '>':
            continue
        targets = resolve(path, base, by_name, docs, cfg.roots)
        if not targets:
            if path.lower() not in cfg.ignored_names:
                yield path, 'missing path'
            continue
        pages = [t for t in targets if t.endswith('.md')]
        if not pages:
            continue
        # A bare name like overview.md can mean several pages: one of them must match.
        if anchor and not any(unquote(anchor[1:]) in headings(t)[0] for t in pages):
            yield path + anchor, 'missing anchor'
        if section and not any(section_found(section, t) for t in pages):
            yield f'{path} section "{section}"', 'missing section'


def check_file(f, cfg, by_name, docs):
    """Yield (line number, line, reference, problem) for each broken reference of one file."""
    try:
        with open(f, encoding='utf-8') as fh:
            lines = fh.read().split('\n')
    except (UnicodeDecodeError, OSError):
        return
    base = os.path.dirname(f)
    fence = ''
    for n, line in enumerate(lines, 1):
        marker = FENCE.match(line) if f.endswith('.md') else None
        if marker and not fence:
            fence = marker.group(1)
        elif marker and marker.group(1) == fence:
            fence = ''
        if fence or marker:
            continue
        found = list(check_bare_paths(line, base, by_name, docs, cfg))
        if f.endswith('.md'):
            found += list(check_markdown_links(f, line, base, cfg))
        for ref, why in found:
            yield n, line, ref, why


def main():
    parser = argparse.ArgumentParser(description=__doc__,
                                     formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument('--docs', help='the docs folder (default: docs, doc or documentation)')
    args = parser.parse_args()
    cfg = Config(docs_config.docs_root(args.docs))
    files = repo_files(cfg.skip)
    docs = [f for f in files if f.startswith(cfg.root + '/')]
    by_name = {}
    for d in (f for f in files if f.startswith(cfg.name_dirs)):
        by_name.setdefault(os.path.basename(d), []).append(d)
    broken, known = [], {}
    for f in (f for f in files if CHECKED.search(f)):
        for n, line, ref, why in check_file(f, cfg, by_name, docs):
            entry = f'{f}:{n}\t{ref}\t{why}'
            reason = cfg.known_reason(f, line)
            if reason:
                known.setdefault(reason, []).append(entry)
            else:
                broken.append(entry)
    for b in broken:
        print(b)
    for reason, entries in known.items():
        print(f'\nKnown: {reason} ({len(entries)}):')
        for k in entries:
            print('  ' + k)
    total = sum(len(e) for e in known.values())
    print(f'\n{len(broken)} broken, {total} known', file=sys.stderr)
    return 1 if broken else 0


if __name__ == '__main__':
    sys.exit(main())
