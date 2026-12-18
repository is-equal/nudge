#!/usr/bin/env python3
"""Check hand-written SVG diagrams against the project's diagram conventions.

Run from the repository root:
  python3 <skill>/scripts/check_svg.py [--docs DIR] [--png DIR] [-v] [SVG ...]
Without files it checks every SVG under the docs folder. With --png it renders each file with
rsvg-convert into DIR, so you can look at the image. --max-width, --font and --background set
the project's values; 0 or 'none' turns that check off. Text widths are estimates (8 px a character at 14 px bold, 6.5 px at
12 px), so a finding near a limit needs a look at the rendered image. Exit code 1 means at least
one file rule failed.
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
MIN_BOX_GAP = 20
MIN_TEXT_MARGIN = 12
MIN_ARROW = 80
LABEL_CLEARANCE = 20
# No script, no external file and no link: a docs viewer shows an SVG as an image.
FORBIDDEN_TAGS = {'script', 'foreignObject', 'image', 'a'}
INHERITED = ('font-size', 'font-weight', 'text-anchor', 'stroke', 'fill', 'stroke-dasharray')
EXTERNAL_URL = re.compile(r'url\(\s*[\'"]?(?!#)|@import')
DEFAULTS = {'max_width': 960, 'font_family': None, 'background': '#FFFFFF'}


def text_width(text, size, bold):
    """Width estimate: 8/14 of the size a character in bold, 6.5/12 in regular."""
    return len(text) * size * ((8 / 14) if bold else (6.5 / 12))


def number(value, default=0.0):
    """The number at the start of an attribute; the default for a missing or relative value."""
    m = re.match(r'\s*(-?\d*\.?\d+(?:e-?\d+)?)\s*(px)?\s*$', value or '')
    return float(m.group(1)) if m else default


def view_box(root):
    """The four numbers of the root viewBox, or None when it is missing or not valid."""
    parts = re.split(r'[\s,]+', (root.get('viewBox') or '').strip())
    try:
        view = [float(v) for v in parts]
    except ValueError:
        return None
    return view if len(view) == 4 else None


def is_background(el, view):
    """The background is a rect at 0,0 that covers the whole view."""
    def covers(key, size):
        return el.get(key, '').strip() == '100%' or number(el.get(key)) >= size
    return (number(el.get('x')) == 0 and number(el.get('y')) == 0
            and covers('width', view[2]) and covers('height', view[3]))


def path_segments(d):
    """Straight segments of a path; arcs and curves only move the pen."""
    tokens = re.findall(r'[MmHhVvLlZzAaCcQqSsTt]|-?\d*\.?\d+(?:e-?\d+)?', d)
    segments, x, y, sx, sy, i, cmd = [], 0.0, 0.0, 0.0, 0.0, 0, None
    sizes = {'A': 7, 'C': 6, 'S': 4, 'Q': 4, 'T': 2}
    while i < len(tokens):
        t = tokens[i]
        if t.isalpha():
            cmd, i = t, i + 1
            if cmd in 'Zz':
                segments.append((x, y, sx, sy))
                x, y = sx, sy
            continue
        rel = cmd.islower()
        up = cmd.upper()
        if up in 'ML':
            nx, ny = float(tokens[i]), float(tokens[i + 1])
            i += 2
            if rel:
                nx, ny = nx + x, ny + y
            if up == 'L':
                segments.append((x, y, nx, ny))
            else:
                sx, sy = nx, ny
                cmd = 'l' if rel else 'L'
            x, y = nx, ny
        elif up == 'H':
            nx = float(tokens[i]) + (x if rel else 0)
            i += 1
            segments.append((x, y, nx, y))
            x = nx
        elif up == 'V':
            ny = float(tokens[i]) + (y if rel else 0)
            i += 1
            segments.append((x, y, x, ny))
            y = ny
        elif up in sizes:
            vals = [float(v) for v in tokens[i:i + sizes[up]]]
            i += sizes[up]
            x, y = (vals[-2] + x, vals[-1] + y) if rel else (vals[-2], vals[-1])
        else:
            i += 1
    return segments


def is_line(d, attrs):
    """An open path with a stroke is a line; a closed one or one with an arc is a shape."""
    if attrs.get('stroke') in (None, 'none'):
        return False
    return attrs.get('fill') == 'none' or not re.search(r'[ZzAa]', d)


class Drawing:
    def __init__(self, root, view):
        self.view = view
        self.texts, self.boxes, self.segments, self.masks = [], [], [], []
        self.walk(root, {})

    def walk(self, el, inherited):
        tag = el.tag.replace(NS, '')
        if tag in ('defs', 'marker', 'title'):
            return
        attrs = dict(inherited)
        move = re.match(r'\s*translate\(\s*(-?[\d.]+)[\s,]*(-?[\d.]*)\s*\)',
                        el.get('transform', ''))
        if move:
            dx, dy = attrs.get('offset', (0.0, 0.0))
            attrs['offset'] = (dx + float(move.group(1)), dy + number(move.group(2)))
        for key in INHERITED:
            if el.get(key) is not None:
                attrs[key] = el.get(key)
        if tag == 'text':
            self.add_text(el, attrs)
        elif tag == 'rect':
            self.add_box(el, attrs)
        elif tag == 'path' and is_line(el.get('d', ''), attrs):
            self.add_segments(path_segments(el.get('d', '')), attrs)
        elif tag == 'line':
            self.add_segments([tuple(number(el.get(k)) for k in ('x1', 'y1', 'x2', 'y2'))], attrs)
        for child in el:
            self.walk(child, attrs)

    def add_segments(self, segments, attrs):
        dx, dy = attrs.get('offset', (0.0, 0.0))
        self.segments += [(a + dx, b + dy, c + dx, d + dy) for a, b, c, d in segments]

    def add_text(self, el, attrs):
        text = ''.join(el.itertext())
        size = number(attrs.get('font-size'), 14)
        bold = attrs.get('font-weight') in ('700', 'bold')
        width = text_width(text, size, bold)
        dx, dy = attrs.get('offset', (0.0, 0.0))
        x, y = number(el.get('x')) + dx, number(el.get('y')) + dy
        anchor = attrs.get('text-anchor', 'start')
        x0 = x - width / 2 if anchor == 'middle' else x - width if anchor == 'end' else x
        self.texts.append({'s': text, 'x0': x0, 'x1': x0 + width, 'y0': y - 0.72 * size,
                           'y1': y + 0.2 * size, 'size': size})

    def add_box(self, el, attrs):
        if is_background(el, self.view):
            return
        dx, dy = attrs.get('offset', (0.0, 0.0))
        x, y = number(el.get('x')) + dx, number(el.get('y')) + dy
        w, h = number(el.get('width')), number(el.get('height'))
        if attrs.get('stroke') in (None, 'none'):
            # A rect without a stroke paints over a line, for example behind a frame title.
            self.masks.append({'x0': x, 'y0': y, 'x1': x + w, 'y1': y + h})
            return
        dashed = attrs.get('stroke-dasharray') is not None
        self.boxes.append({'x0': x, 'y0': y, 'x1': x + w, 'y1': y + h,
                           'group': number(el.get('rx')) >= 14 or dashed})


def same_color(a, b):
    def full(c):
        c = (c or '').strip().upper()
        if re.fullmatch(r'#[0-9A-F]{3}', c):
            return '#' + ''.join(ch * 2 for ch in c[1:])
        return {'WHITE': '#FFFFFF', 'BLACK': '#000000'}.get(c, c)
    return full(a) == full(b)


def file_rules(root, rules):
    """The file rules of the diagram conventions: size, accessibility, background, font, ids."""
    problems = []
    view = view_box(root)
    if view is None:
        problems.append('root has no valid viewBox')
    elif rules['max_width'] and view[2] > rules['max_width']:
        problems.append(f'viewBox width {view[2]:.0f} > {rules["max_width"]}')
    if root.get('role') != 'img':
        problems.append('root has no role="img"')
    if not root.get('aria-label'):
        problems.append('root has no aria-label')
    children = list(root)
    if not children or children[0].tag != NS + 'title':
        problems.append('first child is not <title>')
    background = next((c for c in children if c.tag == NS + 'rect'), None)
    if rules['background'] and (background is None
                                or not same_color(background.get('fill'), rules['background'])
                                or number(background.get('x')) or number(background.get('y'))):
        problems.append(f'first rect is not the {rules["background"]} background')
    if rules['font_family'] and rules['font_family'] not in (root.get('font-family') or ''):
        problems.append(f'root font-family does not name {rules["font_family"]}')
    for el in root.iter():
        tag = el.tag.replace(NS, '')
        if tag in FORBIDDEN_TAGS:
            problems.append(f'forbidden element <{tag}>')
        if any(k.endswith('href') and not el.get(k, '').startswith('#') for k in el.attrib):
            problems.append(f'external reference in <{tag}>')
        elif EXTERNAL_URL.search(' '.join(list(el.attrib.values()) + [el.text or ''])):
            problems.append(f'external url() or @import in <{tag}>')
    ids = [el.get('id') for el in root.iter() if el.get('id')]
    prefixes = {i.split('-', 1)[0] for i in ids if '-' in i}
    if any('-' not in i for i in ids):
        problems.append('an id has no "<prefix>-" form')
    if len(prefixes) > 1:
        problems.append(f'ids use more than one prefix: {sorted(prefixes)}')
    return problems, set(ids)


def inside(t, b):
    cx, cy = (t['x0'] + t['x1']) / 2, (t['y0'] + t['y1']) / 2
    return b['x0'] < cx < b['x1'] and b['y0'] < cy < b['y1']


def distance(seg, t):
    x0, x1 = sorted((seg[0], seg[2]))
    y0, y1 = sorted((seg[1], seg[3]))
    dx = max(t['x0'] - x1, x0 - t['x1'], 0)
    dy = max(t['y0'] - y1, y0 - t['y1'], 0)
    return max(dx, dy) if dx == 0 or dy == 0 else (dx * dx + dy * dy) ** 0.5


def layout_rules(d, view_width, view_height):
    """Estimates for the layout and text rules: margins, overlaps, crossings, gaps."""
    out = []
    boxes = [b for b in d.boxes if not b['group']]
    for t in d.texts:
        if t['x1'] > view_width - 4 or t['x0'] < 4 or t['y1'] > view_height - 4:
            out.append(f'text out of view {t["s"]!r}')
        for b in (b for b in boxes if inside(t, b)):
            margin = min(t['x0'] - b['x0'], b['x1'] - t['x1'])
            if margin < MIN_TEXT_MARGIN:
                out.append(f'text {margin:.0f} px from box edge {t["s"]!r}')
        if any(inside(t, m) for m in d.masks):
            continue
        for s in d.segments:
            if distance(s, t) < 4:
                out.append(f'text on a line {t["s"]!r}')
                break
    for i, a in enumerate(d.texts):
        for b in d.texts[i + 1:]:
            if a['x0'] < b['x1'] and b['x0'] < a['x1'] and a['y0'] < b['y1'] and b['y0'] < a['y1']:
                out.append(f'texts overlap {a["s"]!r} {b["s"]!r}')
    for s in d.segments:
        x0, x1 = sorted((s[0], s[2]))
        y0, y1 = sorted((s[1], s[3]))
        for b in boxes:
            divider = (b['x0'] - 1 <= x0 and x1 <= b['x1'] + 1
                       and b['y0'] - 1 <= y0 and y1 <= b['y1'] + 1)
            if divider:
                continue
            if x0 < b['x1'] - 1 and x1 > b['x0'] + 1 and y0 < b['y1'] - 1 and y1 > b['y0'] + 1:
                out.append(f'line crosses box at ({b["x0"]:.0f},{b["y0"]:.0f})')
    for i, a in enumerate(boxes):
        for b in boxes[i + 1:]:
            gx = max(b['x0'] - a['x1'], a['x0'] - b['x1'])
            gy = max(b['y0'] - a['y1'], a['y0'] - b['y1'])
            gap = max(gx, gy)
            if 0 <= gap < MIN_BOX_GAP:
                out.append(f'boxes {gap:.0f} px apart at ({a["x0"]:.0f},{a["y0"]:.0f})'
                           f' and ({b["x0"]:.0f},{b["y0"]:.0f})')
    return out + label_rules(d, boxes)


def label_rules(d, boxes):
    """An arrow label needs its arrow to be long enough for the label and its clearance."""
    def touches(px, py):
        return any(b['x0'] - 3 <= px <= b['x1'] + 3 and b['y0'] - 3 <= py <= b['y1'] + 3
                   for b in boxes)

    out = []
    for t in d.texts:
        if t['size'] > 12 or any(inside(t, b) for b in boxes):
            continue
        best = None
        for s in d.segments:
            if s[1] == s[3] and s[0] != s[2]:
                lo, hi = sorted((s[0], s[2]))
                if t['x1'] < lo - 2 or t['x0'] > hi + 2:
                    continue
                on_it = t['y0'] - 1 <= s[1] <= t['y1'] + 1
                gap = 0 if on_it else min(abs(s[1] - t['y1']), abs(t['y0'] - s[1]))
                if gap <= 12 and (best is None or gap < best[0]):
                    best = (gap, s, t['x0'] - lo, hi - t['x1'], hi - lo)
        if best is None:
            continue
        gap, s, left, right, length = best
        width = t['x1'] - t['x0']
        problems = []
        needed = max(MIN_ARROW, width + 2 * LABEL_CLEARANCE)
        if touches(s[0], s[1]) and touches(s[2], s[3]) and length < needed - 0.5:
            problems.append(f'arrow {length:.0f} < {needed:.0f}')
        if gap > 8:
            problems.append(f'label {gap:.0f} px from its line')
        if problems:
            out.append(f'label {t["s"]!r}: {", ".join(problems)}')
    return out


def render(path, out_dir):
    if not shutil.which('rsvg-convert'):
        return 'rsvg-convert not found; install librsvg2-bin'
    # The whole path names the PNG, because two folders can hold an SVG of the same name.
    target = os.path.join(out_dir, os.path.relpath(path).replace(os.sep, '__')[:-4] + '.png')
    result = subprocess.run(['rsvg-convert', '-z', '1', path, '-o', target],
                            capture_output=True, text=True)
    return result.stderr.strip() or None


def shared_ids_on_a_page(ids_of, checked, docs):
    """Two SVGs on one page must not share an id, because the second one breaks."""
    failed = 0
    for page in glob.glob(f'{docs}/**/*.md', recursive=True):
        with open(page, encoding='utf-8') as f:
            embedded = re.findall(r'!\[[^\]]*\]\(([^)\s]+\.svg)\)', f.read(), re.S)
        seen = {}
        for rel in embedded:
            svg = os.path.relpath(os.path.join(os.path.dirname(page), rel))
            for i in ids_of.get(svg, ()):
                if i in seen and seen[i] != svg and checked & {svg, seen[i]}:
                    print(f'{page}: id {i!r} is in {seen[i]} and {svg}')
                    failed += 1
                seen.setdefault(i, svg)
    return failed


def main():
    parser = argparse.ArgumentParser(description=__doc__,
                                     formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument('files', nargs='*')
    parser.add_argument('--docs', help='the docs folder (default: docs, doc or documentation)')
    parser.add_argument('--png', metavar='DIR', help='render each file to DIR with rsvg-convert')
    parser.add_argument('-v', '--verbose', action='store_true',
                        help='also print the layout estimates')
    parser.add_argument('--max-width', type=int, default=DEFAULTS['max_width'],
                        help='the largest viewBox width (default: %(default)s; 0: no check)')
    parser.add_argument('--font', help='a font that the root font-family must name')
    parser.add_argument('--background', default=DEFAULTS['background'],
                        help="the color of the first rect (default: %(default)s; 'none': no check)")
    args = parser.parse_args()
    docs = docs_folder.docs_root(args.docs)
    rules = {'max_width': args.max_width or None, 'font_family': args.font,
             'background': None if args.background == 'none' else args.background}
    files = args.files or sorted(glob.glob(f'{docs}/**/*.svg', recursive=True))
    if args.png:
        os.makedirs(args.png, exist_ok=True)
    failed, ids_of = 0, {}
    for path in files:
        try:
            root = ET.parse(path).getroot()
        except ET.ParseError as e:
            print(f'{path}: FILE not valid XML: {e}')
            failed += 1
            continue
        problems, ids = file_rules(root, rules)
        ids_of[os.path.relpath(path)] = ids
        if args.png:
            error = render(path, args.png)
            if error:
                problems.append('render: ' + error)
        view = view_box(root)
        estimates = layout_rules(Drawing(root, view), view[2], view[3]) if view else []
        failed += bool(problems)
        for p in problems:
            print(f'{path}: FILE {p}')
        if args.verbose:
            for e in estimates:
                print(f'{path}: layout {e}')
        elif estimates:
            print(f'{path}: {len(estimates)} layout estimates (run with -v)')
    for other in glob.glob(f'{docs}/**/*.svg', recursive=True):
        path = os.path.relpath(other)
        if path not in ids_of:
            try:
                ids_of[path] = {el.get('id') for el in ET.parse(path).iter() if el.get('id')}
            except ET.ParseError:
                continue
    failed += shared_ids_on_a_page(ids_of, {os.path.relpath(f) for f in files}, docs)
    print(f'{len(files)} files, {failed} with file-rule problems', file=sys.stderr)
    return 1 if failed else 0


if __name__ == '__main__':
    sys.exit(main())
