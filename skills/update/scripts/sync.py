#!/usr/bin/env python3
"""Compare a project's kit copies with the installed nudge kit, and write the kit versions on request.

  python3 sync.py [--check | --apply] [PATH]

PATH is the project root (default: the current folder). The kit copies are the kit blocks
(`<!-- nudge:begin <id> vN -->` ... `<!-- nudge:end <id> -->`) of the instruction file and the
generic rules in the project's rules folder. The instruction file is AGENTS.md when it has a nudge
marker, else CLAUDE.md when it has one (the Claude-only layout). A marker inside fenced code does
not count.

--check (the default) prints a unified diff of each copy that differs and writes nothing.
--apply writes the kit version of each kit block and each generic rule, and adds a missing
generic rule. It replaces only the bytes of each block and keeps the line ends of each file. It
never changes a project section or any other file. It reports and skips:
- a missing kit block, because its place in the file is the project's choice;
- a file that is a link or lies outside the project, because the write would reach another file.
It writes nothing when a kit block appears more than once, because it cannot know which one the
project means.

Exit code: 0 when every copy equals the kit (after --apply: when everything was written), 1 when
something differs, is missing, is a duplicate or was skipped, 2 on a usage error, when the project
has no nudge files, or when a file is not UTF-8.
"""
import sys
from pathlib import Path

KIT_ROOT = Path(__file__).resolve().parent.parent.parent.parent
sys.path.insert(0, str(KIT_ROOT / 'skills' / 'doctor' / 'scripts'))
import doctor  # noqa: E402

USAGE = 'usage: sync.py [--check | --apply] [PATH]'


class NotUtf8(Exception):
    pass


def read_raw(path):
    """Return the text with its own line ends; raise NotUtf8, because a replaced byte is lost on write."""
    try:
        return path.read_bytes().decode('utf-8')
    except UnicodeDecodeError as error:
        raise NotUtf8(f'{path}: not UTF-8 (byte {error.start}); fix the encoding first') from error


def outside_project(root, path):
    """Return True for a link or a path that resolves outside the project root."""
    return path.is_symlink() or not path.resolve().is_relative_to(root)


def line_end(text):
    return '\r\n' if '\r\n' in text.split('\n', 1)[0] + '\n' else '\n'


def block_changes(text, template):
    """Return (new text, [(block id, old block, kit block)], [missing ids], {duplicate id: count}).

    The new text replaces only the span of each changed block, with the block's own line end.
    """
    kit = doctor.blocks(template)
    duplicates = {i: n for i, n in doctor.duplicate_blocks(text).items() if i in kit}
    found = [b for b in doctor.scan_blocks(text)[0] if b.id in kit and b.id not in duplicates]
    mine = {b.id for b in doctor.scan_blocks(text)[0]}
    changed = [b for b in found if b.text != kit[b.id][1]]
    missing = [block_id for block_id in kit if block_id not in mine]
    new_text = text
    for block in sorted(changed, key=lambda b: b.start, reverse=True):
        old = text[block.start:block.end]
        kit_text = kit[block.id][1]
        if not old.endswith('\n'):
            kit_text = kit_text.rstrip('\n')
        new_text = new_text[:block.start] + kit_text.replace('\n', line_end(old)) + new_text[block.end:]
    return new_text, [(b.id, b.text, kit[b.id][1]) for b in changed], missing, duplicates


def rule_changes(root, rules_dir, kit):
    """Return [(kit rule, project path, old text or None)] for each generic rule that differs."""
    found = []
    for kit_rule in sorted((kit / doctor.KIT_RULES).glob('*.md')):
        mine = root / rules_dir / kit_rule.name
        old = read_raw(mine) if mine.is_file() else None
        if old is None or old.replace('\r\n', '\n') != read_raw(kit_rule):
            found.append((kit_rule, mine, old))
    return found


def report(root, layout, changed, missing, duplicates, rules, kit_template):
    doc = layout.instructions
    for block_id, count in duplicates.items():
        print(f'duplicate: {doc} kit block {block_id} appears {count} times; keep one by hand')
    for block_id, old, new in changed:
        print(f'differs: {doc} kit block {block_id}')
        print(doctor.unified(old, new, str(doc), 'kit/templates/AGENTS.md'), end='')
    for block_id in missing:
        print(f'missing: {doc} kit block {block_id}; place it in the file by hand:')
        print(doctor.blocks(kit_template)[block_id][1], end='')
    for kit_rule, mine, old in rules:
        name = mine.relative_to(root)
        if old is None:
            print(f'missing: {name}')
        else:
            print(f'differs: {name}')
            print(doctor.unified(old.replace('\r\n', '\n'), read_raw(kit_rule), str(name),
                                 f'kit/{doctor.KIT_RULES / kit_rule.name}'), end='')


def apply(root, layout, new_text, changed, rules):
    """Write the changes, and return the number of files skipped because they lie outside."""
    skipped = 0
    doc = layout.instructions
    if changed and outside_project(root, root / doc):
        print(f'skipped: {doc} is a link or lies outside the project; update its kit blocks by hand')
        skipped += 1
    elif changed:
        (root / doc).write_bytes(new_text.encode('utf-8'))
        for block_id, _, _ in changed:
            print(f'updated: {doc} kit block {block_id}')
    for kit_rule, mine, old in rules:
        name = mine.relative_to(root)
        if outside_project(root, mine):
            print(f'skipped: {name} is a link or lies outside the project; update it by hand')
            skipped += 1
            continue
        text = read_raw(kit_rule)
        mine.parent.mkdir(parents=True, exist_ok=True)
        mine.write_bytes(text.replace('\n', line_end(old or '')).encode('utf-8'))
        print(f'{"added" if old is None else "updated"}: {name}')
    return skipped


def parse(argv):
    mode, path = '--check', '.'
    for arg in argv:
        if arg in ('--check', '--apply'):
            mode = arg
        elif arg.startswith('-'):
            print(f'unknown option {arg}\n{USAGE}', file=sys.stderr)
            raise SystemExit(2)
        else:
            path = arg
    return mode, Path(path).resolve()


def main(argv):
    mode, root = parse(argv)
    kit = doctor.find_kit(Path(__file__).resolve().parent)
    if kit is None:
        print('kit not found: the update skill needs the whole kit (the plugin or a clone)')
        return 2
    layout = doctor.find_layout(root)
    if layout is None:
        print(f'{root}: no nudge files (neither AGENTS.md nor CLAUDE.md has nudge blocks); use the setup skill')
        return 2
    try:
        return sync(root, layout, kit, mode)
    except NotUtf8 as error:
        print(error)
        return 2


def sync(root, layout, kit, mode):
    template = read_raw(kit / 'templates' / 'AGENTS.md')
    text = read_raw(root / layout.instructions)
    new_text, changed, missing, duplicates = block_changes(text, template)
    rules = rule_changes(root, layout.rules, kit)
    if not (changed or missing or duplicates or rules):
        print('nothing to update: the kit copies equal the kit')
        return 0
    if mode == '--check':
        report(root, layout, changed, missing, duplicates, rules, template)
        return 1
    if duplicates:
        report(root, layout, [], [], duplicates, [], template)
        print('wrote nothing: keep one copy of each kit block, then run again')
        return 1
    skipped = apply(root, layout, new_text, changed, rules)
    for block_id in missing:
        print(f'missing: {layout.instructions} kit block {block_id}; place it in the file by hand')
    return 1 if missing or skipped else 0


if __name__ == '__main__':
    sys.exit(main(sys.argv[1:]))
