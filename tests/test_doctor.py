"""Rules of the doctor's ai layer, checked on small projects in temporary folders."""
import os
import shutil
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

KIT = Path(__file__).resolve().parent.parent
SCRIPT = KIT / 'skills' / 'doctor' / 'scripts' / 'doctor.py'
sys.path.insert(0, str(SCRIPT.parent))
import doctor  # noqa: E402

PROJECT_SECTIONS = {
    'Project': 'A small sample service.',
    'Checks': '- `make test`',
    'Conventions': '- Conventional Commits.',
}


def clean_agents_md():
    """Return the kit template with its project sections filled, as setup writes it."""
    text = (KIT / 'templates' / 'AGENTS.md').read_text(encoding='utf-8')
    for title, body in PROJECT_SECTIONS.items():
        start = text.index(f'## {title}\n')
        guidance_start = text.index('<!--', start)
        guidance_end = text.index('-->', guidance_start) + 3
        text = text[:guidance_start] + body + text[guidance_end:]
    return text


def git(root, *args):
    subprocess.run(['git', '-C', str(root), *args], check=True, capture_output=True)


class ProjectCase(unittest.TestCase):
    """A git project set up like the setup skill writes it."""

    def setUp(self):
        self.root = Path(tempfile.mkdtemp())
        self.addCleanup(shutil.rmtree, self.root)
        git(self.root, 'init', '-q')
        (self.root / 'AGENTS.md').write_text(clean_agents_md(), encoding='utf-8')
        shutil.copytree(KIT / 'templates' / 'rules', self.root / '.agents' / 'rules')
        (self.root / 'Makefile').write_text('test:\n\tgo test ./...\n', encoding='utf-8')
        (self.root / '.gitignore').write_text('HANDOFF.md\n', encoding='utf-8')
        (self.root / 'CLAUDE.md').write_text('@AGENTS.md\n', encoding='utf-8')
        (self.root / '.claude').mkdir()
        os.symlink('../.agents/rules', self.root / '.claude' / 'rules')

    def run_doctor(self):
        return doctor.run(self.root, KIT)

    def errors(self, report):
        return [line for line in report.lines if line.startswith('error')]

    def edit_agents_md(self, old, new):
        path = self.root / 'AGENTS.md'
        text = path.read_text(encoding='utf-8')
        self.assertIn(old, text)
        path.write_text(text.replace(old, new, 1), encoding='utf-8')


class DoctorTest(ProjectCase):
    def test_project_set_up_like_the_template_is_clean(self):
        report = self.run_doctor()
        self.assertEqual(self.errors(report), [])
        self.assertEqual(report.warnings, 0, report.lines)

    def test_drifted_kit_block_is_an_error(self):
        self.edit_agents_md('Cost, secrets,', 'Cost, secrets, pushes,')
        report = self.run_doctor()
        self.assertTrue(any('kit block when-to-ask differs' in e for e in self.errors(report)))

    def test_older_kit_block_version_is_an_error(self):
        self.edit_agents_md('nudge:begin handoff v1', 'nudge:begin handoff v0')
        report = self.run_doctor()
        self.assertTrue(any('kit block handoff is v0, the kit has v1' in e for e in self.errors(report)))

    def test_missing_kit_block_is_an_error(self):
        text = (self.root / 'AGENTS.md').read_text(encoding='utf-8')
        start = text.index('<!-- nudge:begin handoff')
        (self.root / 'AGENTS.md').write_text(text[:start], encoding='utf-8')
        report = self.run_doctor()
        self.assertTrue(any('kit block handoff is missing' in e for e in self.errors(report)))

    def test_handoff_not_ignored_is_reported(self):
        (self.root / '.gitignore').write_text('', encoding='utf-8')
        report = self.run_doctor()
        self.assertTrue(any('HANDOFF.md is not ignored' in e for e in self.errors(report)))

    def test_rule_table_that_disagrees_with_paths_is_reported(self):
        self.edit_agents_md('`GEMINI.md`, ', '')
        report = self.run_doctor()
        self.assertTrue(any('agent-instructions.md names' in e for e in self.errors(report)))

    def test_rule_file_without_a_table_row_is_reported(self):
        (self.root / '.agents' / 'rules' / 'go.md').write_text('---\npaths: "**/*.go"\n---\n# Go\n',
                                                              encoding='utf-8')
        report = self.run_doctor()
        self.assertTrue(any('no row for .agents/rules/go.md' in e for e in self.errors(report)))

    def test_changed_generic_rule_is_an_error(self):
        with open(self.root / '.agents' / 'rules' / 'testing.md', 'a', encoding='utf-8') as rule:
            rule.write('\nUse our staging database.\n')
        report = self.run_doctor()
        self.assertTrue(any('testing.md: differs from the kit' in e for e in self.errors(report)))

    def test_check_command_that_does_not_exist_is_an_error(self):
        self.edit_agents_md('- `make test`', '- `make lint`\n- `scripts/check.sh`')
        errors = self.errors(self.run_doctor())
        self.assertTrue(any('no target lint' in e for e in errors))
        self.assertTrue(any('`scripts/check.sh` does not exist' in e for e in errors))

    def test_doctor_writes_no_file(self):
        git(self.root, 'add', 'AGENTS.md')
        os.utime(self.root / 'AGENTS.md')

        def snapshot():
            return sorted((p, p.stat().st_mtime_ns) for p in self.root.rglob('*') if not p.is_symlink())

        before = snapshot()
        subprocess.run([sys.executable, str(SCRIPT), 'ai', str(self.root), '--changed'], capture_output=True)
        self.assertEqual(before, snapshot())

    def test_without_the_kit_the_comparisons_are_skipped(self):
        alone = Path(tempfile.mkdtemp())
        self.addCleanup(shutil.rmtree, alone)
        shutil.copy(SCRIPT, alone / 'doctor.py')
        self.edit_agents_md('Cost, secrets,', 'Cost, secrets, pushes,')
        result = subprocess.run([sys.executable, str(alone / 'doctor.py'), 'ai', str(self.root)],
                                capture_output=True, text=True)
        self.assertIn('kit not found', result.stdout)
        self.assertNotIn('kit block', result.stdout)
        self.assertEqual(result.returncode, 0, result.stdout)

    def test_error_gives_exit_code_1(self):
        (self.root / '.gitignore').write_text('', encoding='utf-8')
        result = subprocess.run([sys.executable, str(SCRIPT), 'ai', str(self.root)],
                                capture_output=True, text=True)
        self.assertEqual(result.returncode, 1, result.stdout)


class DoctorEdgeTest(ProjectCase):
    def test_claude_md_that_links_to_agents_md_is_fine(self):
        (self.root / 'CLAUDE.md').unlink()
        os.symlink('AGENTS.md', self.root / 'CLAUDE.md')
        self.assertEqual(self.errors(self.run_doctor()), [])

    def test_claude_md_without_the_import_is_an_error(self):
        (self.root / 'CLAUDE.md').write_text('# Notes\n', encoding='utf-8')
        self.assertTrue(any('does not import AGENTS.md' in e for e in self.errors(self.run_doctor())))

    def test_claude_rules_that_is_not_the_link_is_an_error(self):
        (self.root / '.claude' / 'rules').unlink()
        (self.root / '.claude' / 'rules').mkdir()
        self.assertTrue(any('.claude/rules is not a link' in e for e in self.errors(self.run_doctor())))

    def test_make_target_on_a_shared_line_is_found(self):
        (self.root / 'Makefile').write_text('test lint: deps\n\tgo test ./...\n', encoding='utf-8')
        self.assertEqual(self.errors(self.run_doctor()), [])

    def test_missing_npm_script_is_an_error(self):
        (self.root / 'package.json').write_text('{"scripts": {"test": "vitest"}}', encoding='utf-8')
        self.edit_agents_md('- `make test`', '- `npm test`\n- `npm run lint`')
        errors = self.errors(self.run_doctor())
        self.assertEqual(len(errors), 1, errors)
        self.assertIn('no script lint', errors[0])

    def test_paths_as_a_comma_string_match_the_table(self):
        (self.root / '.agents' / 'rules' / 'web.md').write_text(
            '---\npaths: "src/*.{ts,tsx}, package.json"\ntrigger: model_decision\ndescription: Web rules.\n---\n# Web\n', encoding='utf-8')
        self.edit_agents_md('| Tests |', '| `src/*.{ts,tsx}`, `package.json` | [web.md](.agents/rules/web.md) |\n| Tests |')
        self.assertEqual(self.errors(self.run_doctor()), [])

    def test_crlf_agents_md_is_read_like_lf(self):
        path = self.root / 'AGENTS.md'
        path.write_bytes(path.read_bytes().replace(b'\n', b'\r\n'))
        self.assertEqual(self.errors(self.run_doctor()), [])

    def test_broken_link_is_an_error(self):
        self.edit_agents_md('## Conventions\n', '## Conventions\n\nSee [the guide](docs/guide.md).\n')
        self.assertTrue(any('broken link docs/guide.md' in e for e in self.errors(self.run_doctor())))

    def test_block_without_end_marker_is_an_error(self):
        self.edit_agents_md('<!-- nudge:end handoff -->', '')
        self.assertTrue(any('handoff has no end marker' in e for e in self.errors(self.run_doctor())))

    def test_handoff_ignored_only_by_the_local_exclude_is_an_error(self):
        (self.root / '.gitignore').write_text('', encoding='utf-8')
        (self.root / '.git' / 'info').mkdir(exist_ok=True)
        (self.root / '.git' / 'info' / 'exclude').write_text('HANDOFF.md\n', encoding='utf-8')
        self.assertTrue(any('ignored only by' in e for e in self.errors(self.run_doctor())))

    def test_skill_that_breaks_the_spec_is_an_error(self):
        skill = self.root / '.agents' / 'skills' / 'release'
        skill.mkdir(parents=True)
        (skill / 'SKILL.md').write_text('---\nname: Release\ndescription: Cuts a release.\n---\n',
                                        encoding='utf-8')
        errors = self.errors(self.run_doctor())
        self.assertTrue(any('name' in e and 'release' in e for e in errors), errors)

    def test_skill_with_a_tool_only_field_is_a_warning(self):
        skill = self.root / '.claude' / 'skills' / 'release'
        skill.mkdir(parents=True)
        (skill / 'SKILL.md').write_text('---\nname: release\ndescription: Cuts a release.\n'
                                        'disable-model-invocation: true\n---\n', encoding='utf-8')
        report = self.run_doctor()
        self.assertEqual(self.errors(report), [])
        self.assertTrue(any('disable-model-invocation' in line for line in report.lines))

    def test_claude_skill_folder_without_a_matching_agents_skill_is_a_warning(self):
        skill = self.root / '.claude' / 'skills' / 'release'
        skill.mkdir(parents=True)
        (skill / 'SKILL.md').write_text('---\nname: release\ndescription: Cuts a release.\n---\n',
                                        encoding='utf-8')
        report = self.run_doctor()
        self.assertEqual(self.errors(report), [])
        self.assertTrue(any('keep skills in .agents/skills' in line for line in report.lines))

    def test_changed_lists_agent_files_of_a_subfolder_project(self):
        outer = Path(tempfile.mkdtemp())
        self.addCleanup(shutil.rmtree, outer)
        git(outer, 'init', '-q')
        shutil.copytree(self.root, outer / 'sub', symlinks=True, ignore=shutil.ignore_patterns('.git'))
        result = subprocess.run([sys.executable, str(SCRIPT), 'ai', str(outer / 'sub'), '--changed'],
                                capture_output=True, text=True)
        self.assertIn('\n  AGENTS.md', result.stdout)

    def test_duplicate_kit_block_is_an_error(self):
        text = (self.root / 'AGENTS.md').read_text(encoding='utf-8')
        start = text.index('<!-- nudge:begin handoff')
        copy = text[start:].replace('Read `HANDOFF.md`', 'Skip `HANDOFF.md`')
        (self.root / 'AGENTS.md').write_text(text + '\n' + copy, encoding='utf-8')
        self.assertTrue(any('kit block handoff appears 2 times' in e for e in self.errors(self.run_doctor())))

    def test_kit_block_example_in_a_code_fence_is_ignored(self):
        text = (self.root / 'AGENTS.md').read_text(encoding='utf-8')
        start = text.index('<!-- nudge:begin handoff')
        example = text[start:].replace('Read `HANDOFF.md`', 'Skip `HANDOFF.md`')
        self.edit_agents_md('## Conventions\n', f'## Conventions\n\nExample:\n```\n{example}```\n')
        self.assertEqual(self.errors(self.run_doctor()), [])

    def test_marker_with_trailing_space_is_a_marker(self):
        self.edit_agents_md('<!-- nudge:begin handoff v1 -->', '<!-- nudge:begin handoff v1 --> ')
        self.edit_agents_md('<!-- nudge:end handoff -->', '<!-- nudge:end handoff -->\t')
        errors = self.errors(self.run_doctor())
        self.assertEqual(len(errors), 1, errors)
        self.assertIn('kit block handoff differs from the kit', errors[0])

    def test_later_layer_is_not_available(self):
        result = subprocess.run([sys.executable, str(SCRIPT), 'docs', str(self.root)],
                                capture_output=True, text=True)
        self.assertEqual(result.returncode, 2)
        self.assertIn('not available yet', result.stdout)


class RuleFrontmatterTest(ProjectCase):
    def write_rule(self, fields):
        (self.root / '.agents' / 'rules' / 'go.md').write_text(
            '---\npaths:\n  - "**/*.go"\n' + fields + '---\n# Go\n', encoding='utf-8')
        self.edit_agents_md('| Tests |', '| `**/*.go` | [go.md](.agents/rules/go.md) |\n| Tests |')
        return self.run_doctor()

    def go_lines(self, report, kind):
        return [line for line in report.lines if line.startswith(kind) and 'rules/go.md:' in line]

    def test_rule_without_a_trigger_is_an_error(self):
        report = self.write_rule('description: Go rules.\n')
        self.assertTrue(any('trigger is None' in e for e in self.go_lines(report, 'error')))

    def test_rule_with_an_unknown_trigger_is_an_error(self):
        report = self.write_rule('trigger: sometimes\ndescription: Go rules.\n')
        self.assertTrue(any("trigger is 'sometimes'" in e for e in self.go_lines(report, 'error')))

    def test_model_decision_rule_without_a_description_is_an_error(self):
        report = self.write_rule('trigger: model_decision\n')
        self.assertTrue(any('needs a description' in e for e in self.go_lines(report, 'error')))

    def test_glob_trigger_is_a_warning(self):
        report = self.write_rule('trigger: glob\ndescription: Go rules.\n')
        self.assertEqual(self.go_lines(report, 'error'), [])
        self.assertTrue(any('prefer model_decision' in w for w in self.go_lines(report, 'warn')))

    def test_always_on_rule_without_a_description_is_a_warning(self):
        report = self.write_rule('trigger: always_on\n')
        self.assertEqual(self.go_lines(report, 'error'), [])
        self.assertTrue(any('no description' in w for w in self.go_lines(report, 'warn')))

    def test_unquoted_description_with_a_colon_is_a_warning(self):
        report = self.write_rule('trigger: model_decision\ndescription: Go rules: errors and tests.\n')
        self.assertTrue(any('put the value in quotes' in w for w in self.go_lines(report, 'warn')))

    def test_quoted_description_with_a_colon_is_fine(self):
        report = self.write_rule('trigger: model_decision\ndescription: "Go rules: errors and tests."\n')
        self.assertEqual(self.go_lines(report, 'warn'), [])

    def test_folded_description_with_a_colon_is_a_warning(self):
        report = self.write_rule('trigger: model_decision\ndescription: Go rules,\n  for example: errors.\n')
        self.assertTrue(any('put the value in quotes' in w for w in self.go_lines(report, 'warn')))

    def test_frontmatter_line_without_a_key_is_an_error(self):
        report = self.write_rule('trigger: model_decision\ndescription: Go rules.\njust text\n')
        self.assertTrue(any('is not "key: value"' in e for e in self.go_lines(report, 'error')))

    def test_rule_with_trigger_and_description_is_fine(self):
        report = self.write_rule('trigger: model_decision\ndescription: Go rules.\n')
        self.assertEqual(self.errors(report), [])
        self.assertEqual(self.go_lines(report, 'warn'), [])


class ClaudeSkillLinkTest(ProjectCase):
    def setUp(self):
        super().setUp()
        skill = self.root / '.agents' / 'skills' / 'release'
        skill.mkdir(parents=True)
        (skill / 'SKILL.md').write_text('---\nname: release\ndescription: Cuts a release.\n---\n',
                                        encoding='utf-8')
        self.links = self.root / '.claude' / 'skills'

    def warnings(self, report):
        return [line for line in report.lines if line.startswith('warn')]

    def test_missing_skill_link_is_a_warning_with_the_command(self):
        report = self.run_doctor()
        self.assertEqual(self.errors(report), [])
        self.assertTrue(any('ln -s ../../.agents/skills/release .claude/skills/release' in w
                            for w in self.warnings(report)), report.lines)

    def test_skill_link_to_the_agents_skill_is_fine(self):
        self.links.mkdir()
        os.symlink('../../.agents/skills/release', self.links / 'release')
        report = self.run_doctor()
        self.assertEqual(self.errors(report), [])
        self.assertEqual(self.warnings(report), [])

    def test_copied_skill_folder_is_an_error(self):
        shutil.copytree(self.root / '.agents' / 'skills', self.links)
        self.assertTrue(any('is a copy' in e for e in self.errors(self.run_doctor())))

    def test_skill_link_to_another_folder_is_an_error(self):
        other = self.root / 'other' / 'release'
        shutil.copytree(self.root / '.agents' / 'skills' / 'release', other)
        self.links.mkdir()
        os.symlink('../../other/release', self.links / 'release')
        self.assertTrue(any('not to .agents/skills/release' in e for e in self.errors(self.run_doctor())))

    def test_whole_folder_link_is_a_warning(self):
        os.symlink('../.agents/skills', self.links)
        report = self.run_doctor()
        self.assertEqual(self.errors(report), [])
        self.assertTrue(any('prefer one link per skill' in w for w in self.warnings(report)))

    def test_ignored_skill_needs_no_link(self):
        (self.root / '.gitignore').write_text('HANDOFF.md\n.agents/skills/release/\n', encoding='utf-8')
        report = self.run_doctor()
        self.assertEqual(self.errors(report), [])
        self.assertEqual(self.warnings(report), [])



class AgentToolsTest(ProjectCase):
    def record_tools(self, names):
        self.edit_agents_md('A small sample service.', f'A small sample service.\n\nAgent tools: {names}.')

    def test_unlisted_claude_code_skips_the_claude_checks(self):
        self.record_tools('Codex')
        (self.root / 'CLAUDE.md').write_text('# Notes\n', encoding='utf-8')
        report = self.run_doctor()
        self.assertEqual(self.errors(report), [])
        self.assertTrue(any('does not name Claude Code' in line for line in report.lines))

    def test_listed_claude_code_without_claude_md_is_an_error(self):
        self.record_tools('Claude Code, Codex')
        (self.root / 'CLAUDE.md').unlink()
        self.assertTrue(any('CLAUDE.md is missing' in e for e in self.errors(self.run_doctor())))

    def test_rule_trigger_is_checked_only_for_antigravity(self):
        (self.root / '.agents' / 'rules' / 'go.md').write_text('---\npaths:\n  - "**/*.go"\n---\n# Go\n',
                                                              encoding='utf-8')
        self.edit_agents_md('| Tests |', '| `**/*.go` | [go.md](.agents/rules/go.md) |\n| Tests |')
        self.record_tools('Claude Code, Codex')
        self.assertEqual(self.errors(self.run_doctor()), [])
        self.edit_agents_md('Agent tools: Claude Code, Codex.', 'Agent tools: Claude Code, Antigravity.')
        self.assertTrue(any('go.md: trigger is None' in e for e in self.errors(self.run_doctor())))

    def test_gemini_cli_is_an_unknown_tool(self):
        self.record_tools('Claude Code, Gemini CLI')
        report = self.run_doctor()
        self.assertTrue(any('Gemini CLI' in line and line.startswith('warn') for line in report.lines))

    def test_gemini_md_shows_antigravity(self):
        (self.root / 'GEMINI.md').write_text('@AGENTS.md\n', encoding='utf-8')
        self.assertIn(doctor.ANTIGRAVITY, doctor.agent_tools(self.root, doctor.SHARED, '')[0])

    def test_unknown_tool_is_a_warning(self):
        self.record_tools('Claude Code, Zed')
        report = self.run_doctor()
        self.assertEqual(self.errors(report), [])
        self.assertTrue(any('Zed' in line and line.startswith('warn') for line in report.lines))


def make_claude_only(root):
    """Turn the shared-layout project into the Claude-only layout, as setup writes it."""
    text = (root / 'AGENTS.md').read_text(encoding='utf-8').replace('.agents/rules/', '.claude/rules/')
    (root / 'CLAUDE.md').write_text(text, encoding='utf-8')
    (root / 'AGENTS.md').unlink()
    (root / '.claude' / 'rules').unlink()
    (root / '.agents' / 'rules').rename(root / '.claude' / 'rules')
    (root / '.agents').rmdir()


class LayoutTest(ProjectCase):
    def test_agents_md_means_the_shared_layout(self):
        self.assertEqual(doctor.find_layout(self.root), doctor.SHARED)

    def test_claude_md_with_kit_blocks_means_the_claude_only_layout(self):
        make_claude_only(self.root)
        self.assertEqual(doctor.find_layout(self.root), doctor.CLAUDE_ONLY)

    def test_agents_md_without_kit_blocks_has_no_layout(self):
        (self.root / 'AGENTS.md').write_text('# Mine\nhello\n', encoding='utf-8')
        self.assertIsNone(doctor.find_layout(self.root))

    def test_claude_only_project_with_a_foreign_agents_md_is_claude_only(self):
        make_claude_only(self.root)
        (self.root / 'AGENTS.md').write_text('# other tool\n', encoding='utf-8')
        self.assertEqual(doctor.find_layout(self.root), doctor.CLAUDE_ONLY)

    def test_claude_only_project_without_a_tools_line_skips_the_trigger_checks(self):
        make_claude_only(self.root)
        (self.root / '.claude' / 'rules' / 'go.md').write_text('---\npaths:\n  - "**/*.go"\n---\n# Go\n',
                                                              encoding='utf-8')
        path = self.root / 'CLAUDE.md'
        path.write_text(path.read_text(encoding='utf-8').replace(
            '| Tests |', '| `**/*.go` | [go.md](.claude/rules/go.md) |\n| Tests |'), encoding='utf-8')
        self.assertEqual(self.errors(self.run_doctor()), [])

    def test_claude_md_without_kit_blocks_has_no_layout(self):
        (self.root / 'AGENTS.md').unlink()
        self.assertIsNone(doctor.find_layout(self.root))
        self.assertTrue(any('use the setup skill' in e for e in self.errors(self.run_doctor())))

    def test_clean_claude_only_project_is_clean(self):
        make_claude_only(self.root)
        report = self.run_doctor()
        self.assertEqual(self.errors(report), [])
        self.assertEqual(report.warnings, 0, report.lines)

    def test_claude_only_drift_names_claude_md(self):
        make_claude_only(self.root)
        with open(self.root / '.claude' / 'rules' / 'testing.md', 'a', encoding='utf-8') as rule:
            rule.write('\nUse our staging database.\n')
        path = self.root / 'CLAUDE.md'
        path.write_text(path.read_text(encoding='utf-8').replace('Cost, secrets,', 'Cost,'), encoding='utf-8')
        errors = self.errors(self.run_doctor())
        self.assertTrue(any('CLAUDE.md: kit block when-to-ask differs' in e for e in errors), errors)
        self.assertTrue(any('.claude/rules/testing.md: differs from the kit' in e for e in errors), errors)

    def test_claude_only_project_that_names_another_tool_is_an_error(self):
        make_claude_only(self.root)
        path = self.root / 'CLAUDE.md'
        path.write_text(path.read_text(encoding='utf-8').replace(
            'A small sample service.', 'A small sample service.\n\nAgent tools: Claude Code, Codex.'), encoding='utf-8')
        self.assertTrue(any('Claude-only' in e for e in self.errors(self.run_doctor())))


class KitRulesTest(unittest.TestCase):
    """The kit's own rules and template agree, so a project set up from them starts clean."""

    def kit_rules(self):
        return sorted((KIT / 'templates' / 'rules').glob('*.md'))

    def test_template_has_a_row_with_the_paths_of_each_kit_rule(self):
        template = (KIT / 'templates' / 'AGENTS.md').read_text(encoding='utf-8')
        rows = {Path(target).name: files for files, target in doctor.rule_table(template)}
        for rule in self.kit_rules():
            with self.subTest(rule=rule.name):
                self.assertIn(rule.name, rows)
                paths = doctor.rule_paths(doctor.read(rule))
                if paths:
                    self.assertEqual(set(doctor.CODE.findall(rows[rule.name])), paths)

    def test_each_kit_rule_has_a_known_trigger_and_a_description(self):
        for rule in self.kit_rules():
            with self.subTest(rule=rule.name):
                text = doctor.read(rule)
                self.assertEqual(doctor.frontmatter_syntax(text), [])
                fields = doctor.frontmatter(text)
                expected = 'model_decision' if doctor.rule_paths(text) else 'always_on'
                self.assertEqual(fields.get('trigger'), expected)
                self.assertTrue(fields.get('description'))


class NewKitRuleTest(ProjectCase):
    def test_project_without_a_new_kit_rule_gets_a_warning(self):
        (self.root / '.agents' / 'rules' / 'dependencies.md').unlink()
        self.edit_agents_md('[dependencies.md](.agents/rules/dependencies.md)',
                            '[security.md](.agents/rules/security.md)')
        report = self.run_doctor()
        self.assertTrue(any('dependencies.md: the kit rule is not in the project' in line
                            for line in report.lines if line.startswith('warn')), report.lines)

    def test_new_kit_rule_without_a_table_row_is_an_error(self):
        text = (self.root / 'AGENTS.md').read_text(encoding='utf-8')
        row = next(line for line in text.splitlines() if 'rules/security.md' in line)
        self.edit_agents_md(row + '\n', '')
        errors = self.errors(self.run_doctor())
        self.assertTrue(any('Rule files has no row for .agents/rules/security.md' in e for e in errors), errors)


if __name__ == '__main__':
    unittest.main()
