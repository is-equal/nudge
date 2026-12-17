"""Rules of the update skill's sync script, checked on small projects in temporary folders."""
import os
import shutil
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

try:
    from .test_doctor import KIT, ProjectCase, make_claude_only
except ImportError:
    from test_doctor import KIT, ProjectCase, make_claude_only

SCRIPT = KIT / 'skills' / 'update' / 'scripts' / 'sync.py'


class SyncCase(ProjectCase):
    def sync(self, *args):
        return subprocess.run([sys.executable, str(SCRIPT), *args, str(self.root)],
                              capture_output=True, text=True)

    def text(self, name):
        return (self.root / name).read_text(encoding='utf-8')

    def kit_bytes(self, name):
        return (KIT / 'templates' / 'rules' / name).read_bytes()

    def outside(self, name, text):
        """Write a file in a folder outside the project, and return its path."""
        folder = Path(tempfile.mkdtemp())
        self.addCleanup(shutil.rmtree, folder)
        (folder / name).write_text(text, encoding='utf-8')
        return folder / name

    def drift(self):
        """Make the kit block when-to-ask, a project section and the testing rule differ from the kit."""
        self.edit_agents_md('Cost, secrets,', 'Cost,')
        self.edit_agents_md('A small sample service.', 'A small sample service, changed by its team.')
        (self.root / '.agents' / 'rules' / 'testing.md').write_text('# Old testing rules\n', encoding='utf-8')


class SyncTest(SyncCase):
    def test_project_equal_to_the_kit_exits_0(self):
        result = self.sync()
        self.assertEqual(result.returncode, 0, result.stdout)
        self.assertIn('nothing to update', result.stdout)

    def test_check_shows_the_diff_and_changes_nothing(self):
        self.drift()
        before = {name: self.text(name) for name in ['AGENTS.md', '.agents/rules/testing.md']}
        result = self.sync('--check')
        self.assertEqual(result.returncode, 1)
        self.assertIn('+- Cost, secrets,', result.stdout)
        self.assertIn('differs: .agents/rules/testing.md', result.stdout)
        self.assertEqual(before, {name: self.text(name) for name in before})

    def test_apply_updates_a_drifted_kit_block(self):
        self.drift()
        result = self.sync('--apply')
        self.assertEqual(result.returncode, 0, result.stdout)
        self.assertIn('Cost, secrets,', self.text('AGENTS.md'))
        self.assertIn('updated: AGENTS.md kit block when-to-ask', result.stdout)

    def test_apply_updates_a_drifted_generic_rule(self):
        self.drift()
        self.sync('--apply')
        self.assertEqual(self.text('.agents/rules/testing.md'),
                         (KIT / 'templates' / 'rules' / 'testing.md').read_text(encoding='utf-8'))

    def test_apply_keeps_the_project_sections(self):
        self.drift()
        self.sync('--apply')
        self.assertIn('A small sample service, changed by its team.', self.text('AGENTS.md'))

    def test_apply_adds_a_missing_generic_rule(self):
        (self.root / '.agents' / 'rules' / 'writing.md').unlink()
        result = self.sync('--apply')
        self.assertIn('added: .agents/rules/writing.md', result.stdout)
        self.assertTrue((self.root / '.agents' / 'rules' / 'writing.md').is_file())

    def test_missing_kit_block_is_reported_and_not_placed(self):
        text = self.text('AGENTS.md')
        start = text.index('<!-- nudge:begin handoff')
        (self.root / 'AGENTS.md').write_text(text[:start], encoding='utf-8')
        check = self.sync('--check')
        self.assertEqual(check.returncode, 1)
        self.assertIn('missing: AGENTS.md kit block handoff', check.stdout)
        applied = self.sync('--apply')
        self.assertEqual(applied.returncode, 1)
        self.assertNotIn('nudge:begin handoff', self.text('AGENTS.md'))

    def test_apply_keeps_crlf_line_ends(self):
        path = self.root / 'AGENTS.md'
        self.edit_agents_md('Cost, secrets,', 'Cost,')
        path.write_bytes(path.read_bytes().replace(b'\n', b'\r\n'))
        self.sync('--apply')
        data = path.read_bytes()
        self.assertIn(b'Cost, secrets,', data)
        self.assertEqual(data.count(b'\n'), data.count(b'\r\n'))

    def test_project_without_nudge_is_a_usage_error(self):
        (self.root / 'AGENTS.md').unlink()
        self.assertEqual(self.sync().returncode, 2)


class SyncSafetyTest(SyncCase):
    def test_agents_md_without_kit_blocks_is_not_a_nudge_project(self):
        (self.root / 'AGENTS.md').write_text('# Mine\nhello\n', encoding='utf-8')
        (self.root / '.agents' / 'rules' / 'writing.md').unlink()
        result = self.sync('--apply')
        self.assertEqual(result.returncode, 2, result.stdout)
        self.assertIn('no nudge files', result.stdout)
        self.assertEqual(self.text('AGENTS.md'), '# Mine\nhello\n')
        self.assertFalse((self.root / '.agents' / 'rules' / 'writing.md').exists())

    def test_apply_leaves_a_kit_block_example_in_a_code_fence(self):
        text = self.text('AGENTS.md')
        example = text[text.index('<!-- nudge:begin handoff'):].replace('Read `HANDOFF.md`', 'Skip `HANDOFF.md`')
        self.edit_agents_md('## Conventions\n', f'## Conventions\n\nExample:\n```\n{example}```\n')
        self.edit_agents_md('Cost, secrets,', 'Cost,')
        result = self.sync('--apply')
        self.assertEqual(result.returncode, 0, result.stdout)
        self.assertIn('Skip `HANDOFF.md`', self.text('AGENTS.md'))
        self.assertIn('Cost, secrets,', self.text('AGENTS.md'))

    def test_duplicate_kit_block_is_reported_and_not_applied(self):
        text = self.text('AGENTS.md')
        copy = text[text.index('<!-- nudge:begin handoff'):].replace('Read `HANDOFF.md`', 'Skip `HANDOFF.md`')
        (self.root / 'AGENTS.md').write_text(text + '\n' + copy, encoding='utf-8')
        before = self.text('AGENTS.md')
        result = self.sync('--apply')
        self.assertEqual(result.returncode, 1, result.stdout)
        self.assertIn('kit block handoff appears 2 times', result.stdout)
        self.assertEqual(self.text('AGENTS.md'), before)

    def test_apply_does_not_write_through_a_linked_rule(self):
        target = self.outside('testing.md', '# Somebody else\'s file\n')
        rule = self.root / '.agents' / 'rules' / 'testing.md'
        rule.unlink()
        os.symlink(target, rule)
        result = self.sync('--apply')
        self.assertEqual(target.read_text(encoding='utf-8'), '# Somebody else\'s file\n')
        self.assertIn('skipped: .agents/rules/testing.md', result.stdout)
        self.assertEqual(result.returncode, 1, result.stdout)

    def test_apply_does_not_write_through_a_linked_instruction_file(self):
        text = self.text('AGENTS.md').replace('Cost, secrets,', 'Cost,')
        target = self.outside('AGENTS.md', text)
        (self.root / 'AGENTS.md').unlink()
        os.symlink(target, self.root / 'AGENTS.md')
        result = self.sync('--apply')
        self.assertEqual(target.read_text(encoding='utf-8'), text)
        self.assertIn('skipped: AGENTS.md', result.stdout)

    def test_file_that_is_not_utf8_is_an_error_and_stays_unchanged(self):
        path = self.root / 'AGENTS.md'
        self.edit_agents_md('Cost, secrets,', 'Cost,')
        data = path.read_bytes().replace(b'A small sample service.', b'A small sample service \xff.')
        path.write_bytes(data)
        result = self.sync('--apply')
        self.assertEqual(result.returncode, 2, result.stdout)
        self.assertIn('not UTF-8', result.stdout)
        self.assertEqual(path.read_bytes(), data)

    def test_apply_changes_only_the_bytes_of_the_block(self):
        path = self.root / 'AGENTS.md'
        clean = path.read_bytes().replace(b'A small sample service.\n', b'A small sample service.\r\n')
        path.write_bytes(clean.replace(b'Cost, secrets,', b'Cost,'))
        self.sync('--apply')
        self.assertEqual(path.read_bytes(), clean)

    def test_marker_with_trailing_space_is_a_marker(self):
        clean = self.text('AGENTS.md')
        self.edit_agents_md('<!-- nudge:begin handoff v1 -->', '<!-- nudge:begin handoff v1 --> ')
        result = self.sync('--apply')
        self.assertEqual(result.returncode, 0, result.stdout)
        self.assertEqual(self.text('AGENTS.md'), clean)

    def test_apply_keeps_the_crlf_line_ends_of_a_rule(self):
        rule = self.root / '.agents' / 'rules' / 'testing.md'
        rule.write_bytes(b'# Old testing rules\r\n')
        self.sync('--apply')
        self.assertEqual(rule.read_bytes(), self.kit_bytes('testing.md').replace(b'\n', b'\r\n'))


class ClaudeOnlySyncTest(SyncCase):
    def test_foreign_agents_md_does_not_hide_the_claude_only_layout(self):
        make_claude_only(self.root)
        (self.root / 'AGENTS.md').write_text('# other tool\n', encoding='utf-8')
        path = self.root / 'CLAUDE.md'
        path.write_text(self.text('CLAUDE.md').replace('Cost, secrets,', 'Cost,'), encoding='utf-8')
        result = self.sync('--apply')
        self.assertEqual(result.returncode, 0, result.stdout)
        self.assertIn('Cost, secrets,', self.text('CLAUDE.md'))
        self.assertEqual(self.text('AGENTS.md'), '# other tool\n')
        self.assertFalse((self.root / '.agents' / 'rules').exists())

    def test_apply_updates_claude_md_and_the_claude_rules(self):
        make_claude_only(self.root)
        path = self.root / 'CLAUDE.md'
        path.write_text(self.text('CLAUDE.md').replace('Cost, secrets,', 'Cost,'), encoding='utf-8')
        (self.root / '.claude' / 'rules' / 'testing.md').write_text('# Old\n', encoding='utf-8')
        result = self.sync('--apply')
        self.assertEqual(result.returncode, 0, result.stdout)
        self.assertIn('Cost, secrets,', self.text('CLAUDE.md'))
        self.assertIn('updated: .claude/rules/testing.md', result.stdout)
        self.assertFalse((self.root / 'AGENTS.md').exists())
        self.assertFalse((self.root / '.agents').exists())


if __name__ == '__main__':
    unittest.main()
