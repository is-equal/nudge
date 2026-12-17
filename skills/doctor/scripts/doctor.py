#!/usr/bin/env python3
"""Check a project's agent instruction files against the nudge kit. It never writes a file.

  python3 doctor.py [ai] [PATH] [--changed]

PATH is the project root (default: the current folder). Only the `ai` layer exists. Each finding
is one line that starts with ok, warn or error; the exit code is 1 when there is an error.
--changed also lists the agent files that git sees as changed, for the judgment checks.

The kit root is three folders above this script and holds templates/AGENTS.md and
templates/rules/. Without it (the skill installed alone), the checks that compare with the kit are
skipped.

The checks of one agent tool run only when the project uses that tool: the line
`Agent tools: ...` in the instruction file names the tools; without the line, the tool files show
them.
"""
import difflib
import json
import os
import re
import subprocess
import sys
from collections import Counter
from dataclasses import dataclass
from pathlib import Path

LAYERS = {'ai'}
LATER_LAYERS = {'docs', 'code', 'tests'}
KIT_RULES = Path('templates/rules')
AGENT_SKILLS = Path('.agents/skills')
CLAUDE_SKILLS = Path('.claude/skills')
SKILLS_DIRS = [Path('.agents/skills'), Path('.claude/skills'), Path('.github/skills')]
MAX_LINES = 200  # Claude Code's memory docs advise CLAUDE.md files under 200 lines.
TOOL_TERMS = ['AskUserQuestion', 'TodoWrite', 'subagent_type', 'ExitPlanMode', 'ultrathink',
              '--dangerously-skip-permissions', '$ARGUMENTS', 'CLAUDE_PROJECT_DIR']
AGENT_FILES = re.compile(r'^(AGENTS\.md|CLAUDE\.md|GEMINI\.md|HANDOFF\.md|\.agents/|\.claude/)')

BEGIN_LINE = re.compile(r'<!-- nudge:begin (\S+) v(\d+) -->[ \t]*\r?\n?')
END_LINE = re.compile(r'<!-- nudge:end (\S+) -->[ \t]*\r?\n?')
FENCE_LINE = re.compile(r' {0,3}(`{3,}|~{3,})')
HEADING = re.compile(r'^## (.+?)\s*$', re.M)
LINK = re.compile(r'\]\(([^)\s]+)\)')
FENCE = re.compile(r'^```.*?^```', re.M | re.S)
CODE = re.compile(r'`([^`]+)`')

SKILL_FIELDS = {'name', 'description', 'license', 'compatibility', 'metadata', 'allowed-tools'}
SKILL_NAME = re.compile(r'[a-z0-9]+(-[a-z0-9]+)*')
META_ENTRY = re.compile(r'  [A-Za-z0-9_.-]+: *\S.*')
TRIGGERS = {'always_on', 'model_decision', 'glob', 'manual'}
FIELD = re.compile(r'[A-Za-z0-9_-]+:(\s|$)')
QUOTED_START = '"\'[{|>'

CLAUDE_CODE, CODEX, ANTIGRAVITY = 'Claude Code', 'Codex', 'Antigravity'
# The files that show that a project uses a tool, when AGENTS.md has no "Agent tools:" line.
# Codex needs no file of its own, so only the line shows it.
TOOL_FILES = {
    CLAUDE_CODE: ['CLAUDE.md', '.claude'],
    CODEX: ['.codex'],
    ANTIGRAVITY: ['.agents/hooks.json', '.agents/rules.json', '.agents/skills.json', '.agents/agents.json',
                  '.agents/plugins.json', 'GEMINI.md'],
}


@dataclass(frozen=True)
class Layout:
    """Where a project keeps its agent files. setup picks it from the tools of the project."""
    instructions: Path
    rules: Path
    skills: Path
    claude_only: bool


# Any tool, or more than one: neutral files that every tool reads, and links for Claude Code.
SHARED = Layout(Path('AGENTS.md'), Path('.agents/rules'), Path('.agents/skills'), False)
# Claude Code alone: its own files, so the project has no second set of folders.
CLAUDE_ONLY = Layout(Path('CLAUDE.md'), Path('.claude/rules'), Path('.claude/skills'), True)
TOOL_LINE = re.compile(r'^Agent tools: *(.*?)\.?\s*$', re.M)


class Report:
    def __init__(self):
        self.lines = []
        self.errors = 0
        self.warnings = 0

    def ok(self, text):
        self.lines.append(f'ok     {text}')

    def warn(self, text, detail=''):
        self.warnings += 1
        self.lines.append(f'warn   {text}')
        self._detail(detail)

    def error(self, text, detail=''):
        self.errors += 1
        self.lines.append(f'error  {text}')
        self._detail(detail)

    def notice(self, text):
        self.lines.append(f'note   {text}')

    def _detail(self, detail):
        self.lines.extend('         ' + line for line in detail.splitlines())


def read(path):
    """Return the text with LF line ends; a byte that is not UTF-8 becomes U+FFFD."""
    return path.read_bytes().decode('utf-8', errors='replace').replace('\r\n', '\n')


def find_kit(script_dir):
    """Return the kit root, the folder that holds skills/, or None. script_dir is skills/<skill>/scripts."""
    root = script_dir.parent.parent.parent
    if (root / 'templates' / 'AGENTS.md').is_file() and (root / KIT_RULES / 'agent-instructions.md').is_file():
        return root
    return None


def find_layout(root):
    """Return the layout of a project that uses nudge, or None.

    Only a nudge marker shows the layout, because another tool may own a plain AGENTS.md.
    """
    for layout in (SHARED, CLAUDE_ONLY):
        path = root / layout.instructions
        if path.is_file() and has_marker(read(path)):
            return layout
    return None


def agent_tools(root, layout, text):
    """Return (tools, recorded): the tools that the "Agent tools:" line names, or else the ones
    whose files the project has. The Claude-only layout means Claude Code."""
    line = TOOL_LINE.search(text)
    if line:
        return {name.strip() for name in line.group(1).split(',') if name.strip()}, True
    if layout.claude_only:
        return {CLAUDE_CODE}, False
    return {tool for tool, files in TOOL_FILES.items() if any((root / f).exists() for f in files)}, False


def split_list(value):
    """Split a comma list, but not on a comma inside braces, as in "*.{ts,tsx}"."""
    items, depth, item = [], 0, ''
    for char in value:
        depth += {'{': 1, '}': -1}.get(char, 0)
        if char == ',' and depth == 0:
            items.append(item)
            item = ''
        else:
            item += char
    return [i.strip().strip('\'"') for i in [*items, item] if i.strip()]


@dataclass(frozen=True)
class Block:
    """One nudge block: its id and version, its span in the text, and its text with LF line ends."""
    id: str
    version: int
    start: int
    end: int
    text: str


def scan_blocks(text):
    """Return ([Block], [ids of begin markers without an end marker]).

    A marker counts only on its own line and outside fenced code, because a doc may show a block
    as an example. The text may have CRLF line ends.
    """
    found, unclosed, fence, open_block, offset = [], [], None, None, 0
    for line in text.splitlines(keepends=True):
        start, offset = offset, offset + len(line)
        fence_mark = FENCE_LINE.match(line)
        if fence:
            if fence_mark and fence_mark.group(1)[0] == fence[0] and len(fence_mark.group(1)) >= len(fence) \
                    and not line.strip().strip(fence[0]):
                fence = None
            continue
        if fence_mark:
            fence = fence_mark.group(1)
            continue
        if open_block is None:
            begin = BEGIN_LINE.fullmatch(line)
            if begin:
                open_block = (begin.group(1), int(begin.group(2)), start)
            continue
        end = END_LINE.fullmatch(line)
        if end and end.group(1) == open_block[0]:
            block_id, version, block_start = open_block
            body = text[block_start:offset].replace('\r\n', '\n')
            found.append(Block(block_id, version, block_start, offset, body.rstrip('\n') + '\n'))
            open_block = None
    if open_block:
        unclosed.append(open_block[0])
    return found, unclosed


def has_marker(text):
    found, unclosed = scan_blocks(text)
    return bool(found or unclosed)


def blocks(text):
    """Return {id: (version, block text)} for each nudge block, the first one of an id."""
    found = {}
    for block in scan_blocks(text)[0]:
        found.setdefault(block.id, (block.version, block.text))
    return found


def duplicate_blocks(text):
    """Return {id: count} for each block id that appears more than once."""
    counts = Counter(block.id for block in scan_blocks(text)[0])
    return {block_id: count for block_id, count in counts.items() if count > 1}


def project_sections(template):
    kept, last = '', 0
    for block in scan_blocks(template)[0]:
        kept += template[last:block.start]
        last = block.end
    return HEADING.findall(kept + template[last:])


def section(text, title):
    match = re.search(rf'^## {re.escape(title)}\s*$\n(.*?)(?=^## |\Z)', text, re.M | re.S)
    return match.group(1) if match else None


def unified(old, new, old_name, new_name):
    return ''.join(difflib.unified_diff(old.splitlines(True), new.splitlines(True), old_name, new_name))


def frontmatter(text):
    """Return the top-level fields as {key: str, list, dict or None}, or None without frontmatter.

    It reads only the forms that agent files use: "key: value", a list of "- item" lines,
    indented continuation lines and one level of "key: value" under metadata.
    """
    lines = text.split('\n')
    if lines[0] != '---' or '---' not in lines[1:]:
        return None
    fields, key = {}, None
    for line in lines[1:lines.index('---', 1)]:
        if not line.strip() or line.lstrip().startswith('#'):
            continue
        if not line[0].isspace():
            key, _, value = line.partition(':')
            value = value.strip()
            if value.startswith('['):
                fields[key] = split_list(value.strip('[]'))
            else:
                fields[key] = {} if key == 'metadata' and not value else value.strip('\'"')
        elif line.strip().startswith('- ') and (fields.get(key) == '' or isinstance(fields.get(key), list)):
            fields[key] = [*(fields[key] or []), line.strip()[2:].strip().strip('\'"')]
        elif isinstance(fields.get(key), dict) and META_ENTRY.fullmatch(line):
            sub, _, value = line.strip().partition(':')
            fields[key][sub] = value.strip()
        elif isinstance(fields.get(key), str):
            fields[key] = (fields[key] + ' ' + line.strip()).strip()
        elif key:
            fields[key] = None
    return fields


def rule_paths(text):
    fields = frontmatter(text) or {}
    paths = fields.get('paths')
    if isinstance(paths, str):
        return set(split_list(paths))
    return set(paths or [])


def skill_problems(folder):
    """Return the ways a skill folder breaks the Agent Skills specification (agentskills.io)."""
    skill = folder / 'SKILL.md'
    if not skill.is_file():
        return ['no SKILL.md']
    text = read(skill)
    fields = frontmatter(text)
    if fields is None:
        return ['no YAML frontmatter']
    found = []
    name, description = fields.get('name', ''), fields.get('description', '')
    if not (isinstance(name, str) and SKILL_NAME.fullmatch(name) and len(name) <= 64):
        found.append(f'name {name!r}: 1-64 of a-z, 0-9 and single inner hyphens')
    if name != folder.name:
        found.append(f'name {name!r} differs from the folder name')
    if not (isinstance(description, str) and 1 <= len(description) <= 1024):
        found.append('description: 1-1024 characters')
    if len(fields.get('compatibility') or '') > 500:
        found.append('compatibility: at most 500 characters')
    if 'metadata' in fields and not isinstance(fields['metadata'], dict):
        found.append('metadata: a map from string keys to string values')
    for target in LINK.findall(FENCE.sub('', text)):
        target = target.split('#')[0]
        if target and '://' not in target and not (folder / target).exists():
            found.append(f'missing file {target}')
    return found


def skill_risks(folder):
    """Return the skill features that only some tools read, or that run commands without a prompt."""
    text = read(folder / 'SKILL.md')
    fields = frontmatter(text) or {}
    found = [f'field {k} is not in the Agent Skills spec; only some tools read it'
             for k in fields if k not in SKILL_FIELDS]
    if 'allowed-tools' in fields:
        found.append('sets allowed-tools, which some tools grant without asking')
    if '!`' in text:
        found.append('runs a shell command when it loads (!`...`)')
    return found


def check_blocks(report, doc, text, kit_template):
    kit = blocks(kit_template)
    mine = blocks(text)
    duplicates = duplicate_blocks(text)
    unclosed = scan_blocks(text)[1]
    for block_id, (version, kit_text) in kit.items():
        if block_id in duplicates:
            report.error(f'{doc}: kit block {block_id} appears {duplicates[block_id]} times; keep one')
            continue
        if block_id not in mine:
            reason = 'has no end marker' if block_id in unclosed else 'is missing'
            report.error(f'{doc}: kit block {block_id} {reason}; copy it from the kit template',
                         kit_text)
            continue
        my_version, my_text = mine[block_id]
        if my_text == kit_text:
            report.ok(f'{doc}: kit block {block_id} v{version}')
            continue
        what = f'is v{my_version}, the kit has v{version}' if my_version != version else 'differs from the kit'
        report.error(f'{doc}: kit block {block_id} {what}; run the update skill',
                     unified(my_text, kit_text, str(doc), 'kit/templates/AGENTS.md'))
    for block_id in mine.keys() - kit.keys():
        report.warn(f'{doc}: block {block_id} is not in the kit template')


def check_sections(report, doc, text, template):
    for title in project_sections(template):
        body = section(text, title)
        if body is None:
            report.error(f'{doc}: section "## {title}" is missing')
        elif not re.sub(r'<!--.*?-->', '', body, flags=re.S).strip():
            report.warn(f'{doc}: section "## {title}" is empty or has only the template guidance')
        else:
            report.ok(f'{doc}: section "## {title}"')


def rule_table(text):
    """Return [(files cell, link target)] from the Rule files section."""
    body = section(text, 'Rule files') or ''
    rows = []
    for line in body.splitlines():
        cells = [c.strip() for c in line.strip().strip('|').split('|')]
        if len(cells) < 2 or set(cells[0]) <= set('-: '):
            continue
        link = LINK.search(cells[1])
        if link:
            rows.append((cells[0], link.group(1)))
    return rows


def check_rule_table(report, root, layout, text):
    doc = layout.instructions
    rows = rule_table(text)
    rules_dir = root / layout.rules
    listed = set()
    for files, target in rows:
        path = (root / target).resolve()
        listed.add(path)
        if not path.is_file():
            report.error(f'{doc}: Rule files names {target}, which does not exist')
            continue
        paths = rule_paths(read(path))
        named = set(CODE.findall(files))
        if paths and named != paths:
            report.error(f'{doc}: Rule files row of {target} names {sorted(named)}, '
                         f'its paths: is {sorted(paths)}')
        elif not paths and named:
            report.warn(f'{doc}: Rule files row of {target} names files, but the rule has no paths:')
        else:
            report.ok(f'{doc}: Rule files row of {target}')
    if rules_dir.is_dir():
        for rule in sorted(rules_dir.glob('*.md')):
            if rule.resolve() not in listed:
                report.error(f'{doc}: Rule files has no row for {layout.rules / rule.name}')


def frontmatter_syntax(text):
    """Return [(level, problem)] for frontmatter lines that a YAML parser reads wrong or rejects.

    A plain value that holds ": " is a YAML error, and some tools then drop the whole file.
    """
    lines = text.split('\n')
    if lines[0] != '---':
        return []
    if '---' not in lines[1:]:
        return [('error', 'the frontmatter has no closing ---')]
    found, plain_key = [], None
    for number, line in enumerate(lines[1:lines.index('---', 1)], 2):
        if not line.strip() or line.lstrip().startswith('#'):
            continue
        if line[0].isspace():
            value = line.strip()
        elif FIELD.match(line):
            plain_key, value = line.partition(':')[0], line.partition(':')[2].strip()
            if not value or value[0] in QUOTED_START:
                plain_key = None
        else:
            found.append(('error', f'line {number} is not "key: value"'))
            plain_key = None
            continue
        if plain_key and (': ' in value or value.endswith(':')):
            found.append(('warn', f'line {number}: the value of {plain_key} has ": " without quotes, '
                                  'which breaks YAML; put the value in quotes'))
            plain_key = None
    return found


def check_rule_frontmatter(report, root, rules_dir, tools):
    """Check that each rule's frontmatter parses, and its trigger and description for Antigravity.

    Antigravity drops a rule without a known trigger; the other tools ignore both fields.
    """
    for rule in rule_files(root, rules_dir):
        name = rules_dir / rule.name
        text = read(rule)
        problems = frontmatter_syntax(text)
        for level, problem in problems:
            getattr(report, level)(f'{name}: {problem}')
        if ANTIGRAVITY in tools:
            check_trigger(report, name, frontmatter(text) or {}, clean=not problems)


def check_trigger(report, name, fields, clean):
    trigger, description = fields.get('trigger'), fields.get('description')
    if trigger not in TRIGGERS:
        report.error(f'{name}: trigger is {trigger!r}; use model_decision, or always_on for a rule '
                     'without paths:')
        return
    if trigger == 'glob':
        report.warn(f'{name}: trigger: glob is not loaded by some tools; prefer model_decision')
    if trigger == 'model_decision' and not description:
        report.error(f'{name}: trigger: model_decision needs a description')
    elif not description:
        report.warn(f'{name}: no description')
    elif clean:
        report.ok(f'{name}: trigger {trigger} and description')


def check_generic_rules(report, root, rules_dir, kit):
    for kit_rule in sorted((kit / KIT_RULES).glob('*.md')):
        mine = root / rules_dir / kit_rule.name
        if not mine.is_file():
            report.warn(f'{rules_dir / kit_rule.name}: the kit rule is not in the project; run the update skill')
        elif read(mine) == read(kit_rule):
            report.ok(f'{rules_dir / kit_rule.name}: same as the kit')
        else:
            report.error(f'{rules_dir / kit_rule.name}: differs from the kit (an older kit copy: run the '
                         f'update skill; a local edit: move the project line to the project instructions or a project rule)',
                         unified(read(mine), read(kit_rule), str(rules_dir / kit_rule.name),
                                 f'kit/{KIT_RULES / kit_rule.name}'))


def npm_scripts(root):
    """Return the script names of the root package.json, or None without one."""
    manifest = root / 'package.json'
    if not manifest.is_file():
        return None
    try:
        scripts = json.loads(read(manifest)).get('scripts', {})
    except (ValueError, AttributeError):
        return None
    return set(scripts) if isinstance(scripts, dict) else set()


def npm_script_name(words):
    """Return X for `npm run X`, `pnpm run X`, `yarn run X`, `npm test` or `npm start`."""
    if words[0] not in ('npm', 'pnpm', 'yarn') or len(words) < 2:
        return None
    if words[1] == 'run' and len(words) > 2:
        return words[2]
    if words[1] in ('test', 'start'):
        return words[1]
    return None


def check_commands(report, root, doc, text):
    body = section(text, 'Checks')
    if body is None:
        return
    makefile = root / 'Makefile'
    targets = set()
    if makefile.is_file():
        for names in re.findall(r'^([^:#=\s][^:=]*?):(?!=)', read(makefile), re.M):
            targets.update(names.split())
    scripts = npm_scripts(root)
    seen = set()
    for span in dict.fromkeys(CODE.findall(body)):
        words = span.split()
        if not words:
            continue
        first = words[0]
        script = npm_script_name(words)
        if script and scripts is not None:
            if script in scripts:
                report.ok(f'{doc}: check `{span}`')
            else:
                report.error(f'{doc}: check `{span}`: package.json has no script {script}')
            continue
        if first == 'make' and len(words) > 1 and makefile.is_file():
            target = words[1]
            if target.startswith('-') or '=' in target:
                continue
            if target in targets:
                report.ok(f'{doc}: check `{span}`')
            else:
                report.error(f'{doc}: check `{span}`: the Makefile has no target {target}')
            continue
        if '/' not in first or any(c in first for c in '*?<>$') or '...' in first or '://' in first:
            continue
        if first in seen:
            continue
        seen.add(first)
        if (root / first).exists():
            report.ok(f'{doc}: check `{first}` exists')
        else:
            report.error(f'{doc}: check `{first}` does not exist')


def check_links(report, root, files):
    broken = 0
    for path in files:
        for target in LINK.findall(FENCE.sub('', read(path))):
            target = target.split('#')[0]
            if not target or '://' in target or target.startswith('mailto:'):
                continue
            if not (path.parent / target).exists():
                broken += 1
                report.error(f'{path.relative_to(root)}: broken link {target}')
    if not broken:
        report.ok(f'links in the instructions and the rule files ({len(files)} files)')


def check_claude(report, root):
    """Check the shared layout's CLAUDE.md and links, because Claude Code reads only its own files."""
    claude = root / 'CLAUDE.md'
    if not claude.is_file():
        report.error('CLAUDE.md is missing; Claude Code needs it with the line @AGENTS.md')
    elif claude.resolve() == (root / 'AGENTS.md').resolve():
        report.ok('CLAUDE.md links to AGENTS.md')
    elif '@AGENTS.md' in read(claude).split('\n'):
        report.ok('CLAUDE.md imports AGENTS.md')
    else:
        report.error('CLAUDE.md does not import AGENTS.md; add a line @AGENTS.md')
    link = root / '.claude' / 'rules'
    if not link.exists() and not link.is_symlink():
        return
    if link.is_symlink() and link.resolve() == (root / SHARED.rules).resolve():
        report.ok('.claude/rules links to .agents/rules')
    else:
        report.error('.claude/rules is not a link to ../.agents/rules')


def skill_folders(root):
    """Return the skill folders of the project, each once, from the usual skill folders."""
    found = {}
    for base in SKILLS_DIRS:
        if (root / base).is_dir():
            for folder in sorted((root / base).iterdir()):
                if folder.is_dir():
                    found.setdefault(folder.resolve(), folder)
    return list(found.values())


def ignored_by_git(root, path):
    return git(root, 'check-ignore', '-q', str(path.relative_to(root))).returncode == 0


def check_skills(report, root):
    folders = skill_folders(root)
    ignored = [f for f in folders if ignored_by_git(root, f)]
    if ignored:
        report.notice(f'skipped {len(ignored)} skills that git ignores (installed, not the project\'s)')
    for folder in folders:
        if folder in ignored:
            continue
        name = folder.relative_to(root)
        problems = skill_problems(folder)
        for problem in problems:
            report.error(f'{name}: {problem}')
        if not problems:
            report.ok(f'{name}: Agent Skills format')
            for risk in skill_risks(folder):
                report.warn(f'{name}: {risk}')


def check_claude_skills(report, root):
    """Check that Claude Code sees each project skill through a link, because it reads only .claude/skills."""
    source, target = root / AGENT_SKILLS, root / CLAUDE_SKILLS
    if target.is_symlink():
        if source.is_dir() and target.resolve() == source.resolve():
            report.warn(f'{CLAUDE_SKILLS} links to the whole {AGENT_SKILLS} folder; it works but Claude Code '
                        'does not document it; prefer one link per skill')
        else:
            report.error(f'{CLAUDE_SKILLS} is a link, but not to {AGENT_SKILLS}')
        return
    skills = sorted(f for f in source.iterdir() if f.is_dir()) if source.is_dir() else []
    for folder in skills:
        if not ignored_by_git(root, folder):
            check_claude_skill_link(report, folder, target / folder.name)
    if target.is_dir():
        for entry in sorted(target.iterdir()):
            if not entry.is_symlink() and not (source / entry.name).exists() and not ignored_by_git(root, entry):
                report.warn(f'{CLAUDE_SKILLS / entry.name}: keep skills in {AGENT_SKILLS} and link them here')


def check_claude_skill_link(report, folder, link):
    name = CLAUDE_SKILLS / folder.name
    if link.is_symlink() and link.resolve() == folder.resolve():
        report.ok(f'{name} links to {AGENT_SKILLS / folder.name}')
    elif link.is_symlink():
        report.error(f'{name} links to {os.readlink(link)}, not to {AGENT_SKILLS / folder.name}')
    elif link.exists():
        report.error(f'{name} is a copy of a skill, which goes stale; replace it with a link: '
                     f'rm -r {name} && ln -s ../../{AGENT_SKILLS / folder.name} {name}')
    else:
        report.warn(f'{name} is missing, so Claude Code does not see the skill; '
                    f'mkdir -p {CLAUDE_SKILLS} && ln -s ../../{AGENT_SKILLS / folder.name} {name}')


def git(root, *args):
    # --no-optional-locks keeps `git status` from refreshing .git/index, so the doctor writes nothing.
    return subprocess.run(['git', '--no-optional-locks', '-C', str(root), *args], capture_output=True, text=True)


def check_handoff(report, root):
    if git(root, 'rev-parse', '--git-dir').returncode != 0:
        report.warn('HANDOFF.md: not a git repository, so the ignore line was not checked')
    else:
        check_handoff_ignored(report, root)


def check_handoff_ignored(report, root):
    top = Path(git(root, 'rev-parse', '--show-toplevel').stdout.strip()).resolve()
    result = git(root, 'check-ignore', '-v', '--no-index', 'HANDOFF.md')
    source = Path(result.stdout.split(':', 1)[0]).expanduser() if result.returncode == 0 else None
    if source is not None and not source.is_absolute():
        source = top / source
    shared = source is not None and source.resolve().is_relative_to(top) \
        and not source.resolve().is_relative_to(top / '.git')
    if shared:
        report.ok('HANDOFF.md is ignored by git')
    elif source is not None:
        report.error(f'HANDOFF.md is ignored only by {source}; add the line HANDOFF.md to the project\'s .gitignore')
    else:
        report.error('HANDOFF.md is not ignored; add the line HANDOFF.md to the .gitignore')


def check_size_and_terms(report, layout, text):
    doc = layout.instructions
    count = len(text.splitlines())
    if count > MAX_LINES:
        report.warn(f'{doc}: {count} lines; Claude Code advises under {MAX_LINES}; '
                    'move details to docs or path-scoped rules')
    else:
        report.ok(f'{doc}: {count} lines')
    if layout.claude_only:
        return
    for number, line in enumerate(text.splitlines(), 1):
        for term in TOOL_TERMS:
            if term in line:
                report.warn(f'{doc}:{number}: {term} is a feature of one tool; move it to that tool\'s file')


def check_tools(report, root, layout, tools, recorded):
    doc = layout.instructions
    if not recorded:
        report.notice(f'{doc} has no "Agent tools:" line; the files show: {", ".join(sorted(tools)) or "none"}')
        return
    unknown = tools - TOOL_FILES.keys()
    if unknown:
        report.warn(f'{doc}: Agent tools names {", ".join(sorted(unknown))}, which the kit does not know')
    if layout.claude_only and tools != {CLAUDE_CODE}:
        report.error(f'{doc}: Agent tools names more than Claude Code, but the project has the Claude-only '
                     'layout; run the setup skill to move it to AGENTS.md and .agents/')
    for tool in sorted(TOOL_FILES.keys() - tools - {CODEX}):
        found = [f for f in TOOL_FILES[tool] if (root / f).exists()]
        if found and not layout.claude_only:
            report.warn(f'{found[0]} exists, but Agent tools does not name {tool}')
    report.ok(f'{doc}: agent tools {", ".join(sorted(tools))}')


def changed_files(root):
    """Return the changed agent files under root, relative to root, or None outside git."""
    prefix = git(root, 'rev-parse', '--show-prefix')
    result = git(root, 'status', '--porcelain', '-z', '--untracked-files=all', '--', '.')
    if prefix.returncode != 0 or result.returncode != 0:
        return None
    entries = result.stdout.split('\0')
    names, skip = [], False
    for entry in entries:
        if skip or not entry:
            skip = False
            continue
        if entry[0] in 'RC':
            skip = True  # A rename entry is followed by its old path.
        names.append(entry[3:].removeprefix(prefix.stdout.strip()))
    return sorted(n for n in names if AGENT_FILES.match(n))


def rule_files(root, rules_dir):
    folder = root / rules_dir
    return sorted(folder.glob('*.md')) if folder.is_dir() else []


def run(root, kit):
    report = Report()
    layout = find_layout(root)
    if layout is None:
        report.error('neither AGENTS.md nor CLAUDE.md has nudge blocks; use the setup skill')
        return report
    doc = layout.instructions
    text = read(root / doc)
    tools, recorded = agent_tools(root, layout, text)
    report.notice(f'layout: {"Claude-only (CLAUDE.md, .claude/)" if layout.claude_only else "shared (AGENTS.md, .agents/)"}')
    check_tools(report, root, layout, tools, recorded)
    if kit is None:
        report.notice('kit not found (skill installed alone); skipped the comparisons with the kit')
    else:
        template = read(kit / 'templates' / 'AGENTS.md')
        check_blocks(report, doc, text, template)
        check_sections(report, doc, text, template)
    check_rule_table(report, root, layout, text)
    # Without a record, a tool may hide behind no file, so the Antigravity checks run. The
    # Claude-only layout means Claude Code alone.
    check_rule_frontmatter(report, root, layout.rules,
                           tools if recorded or layout.claude_only else tools | {ANTIGRAVITY})
    if kit is not None:
        check_generic_rules(report, root, layout.rules, kit)
    check_commands(report, root, doc, text)
    check_links(report, root, [root / doc, *rule_files(root, layout.rules)])
    if CLAUDE_CODE in tools and not layout.claude_only:
        check_claude(report, root)
        check_claude_skills(report, root)
    check_skills(report, root)
    check_handoff(report, root)
    check_size_and_terms(report, layout, text)
    return report


def parse(argv):
    layer, path, changed = 'ai', '.', False
    for arg in argv:
        if arg == '--changed':
            changed = True
        elif arg in LAYERS | LATER_LAYERS:
            layer = arg
        elif arg.startswith('-'):
            print(f'unknown option {arg}\nusage: doctor.py [ai] [PATH] [--changed]', file=sys.stderr)
            raise SystemExit(2)
        else:
            path = arg
    return layer, Path(path), changed


def main(argv):
    layer, path, changed = parse(argv)
    if layer in LATER_LAYERS:
        print(f'The {layer} layer is not available yet; only ai exists.')
        return 2
    root = path.resolve()
    if not root.is_dir():
        print(f'{path} is not a folder')
        return 2
    report = run(root, find_kit(Path(__file__).resolve().parent))
    print(f'nudge doctor ai: {root}')
    print('\n'.join(report.lines))
    if changed:
        files = changed_files(root)
        if files is None:
            print('changed agent files: not a git repository')
        else:
            print('changed agent files:' + ''.join(f'\n  {f}' for f in files) if files else 'changed agent files: none')
    print(f'{report.errors} errors, {report.warnings} warnings')
    return 1 if report.errors else 0


if __name__ == '__main__':
    sys.exit(main(sys.argv[1:]))
