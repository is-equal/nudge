"""The release version script: the next version and notes for the commits since the last tag."""
import os
import shutil
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

KIT = Path(__file__).resolve().parent.parent
SCRIPT = KIT / 'scripts' / 'next_version.py'

# Git runs with no user or system config, so the tests never sign with the person's key.
GIT_ENV = {
    **os.environ,
    'GIT_CONFIG_GLOBAL': os.devnull,
    'GIT_CONFIG_NOSYSTEM': '1',
    'GIT_AUTHOR_NAME': 'test', 'GIT_AUTHOR_EMAIL': 'test@example.invalid',
    'GIT_COMMITTER_NAME': 'test', 'GIT_COMMITTER_EMAIL': 'test@example.invalid',
}


class NextVersionCase(unittest.TestCase):
    def setUp(self):
        self.repo = Path(tempfile.mkdtemp())
        self.addCleanup(shutil.rmtree, self.repo)
        self.git('init', '-q', '-b', 'main')

    def git(self, *args):
        subprocess.run(['git', *args], cwd=self.repo, env=GIT_ENV, check=True, capture_output=True)

    def commit(self, message):
        self.git('commit', '-q', '--allow-empty', '-m', message)

    def run_script(self, *args):
        out = subprocess.run([sys.executable, str(SCRIPT), *args], cwd=self.repo, env=GIT_ENV,
                             capture_output=True, text=True)
        self.assertEqual(out.returncode, 0, out.stderr)
        return out.stdout.strip()

    def test_the_first_feature_without_a_tag_is_0_1_0(self):
        self.commit('chore: start')
        self.commit('feat: add a tool')
        self.assertEqual(self.run_script(), '0.1.0')

    def test_only_chores_docs_and_tests_make_no_release(self):
        self.commit('feat: add a tool')
        self.git('tag', 'v0.1.0')
        for message in ('chore: tidy', 'docs: explain', 'test: cover', 'ci: build', 'refactor: split'):
            self.commit(message)
        self.assertEqual(self.run_script(), '')

    def test_a_fix_raises_the_patch(self):
        self.commit('feat: add a tool')
        self.git('tag', 'v0.3.1')
        self.commit('fix: handle an empty file')
        self.assertEqual(self.run_script(), '0.3.2')

    def test_a_feature_raises_the_minor_and_resets_the_patch(self):
        self.commit('feat: add a tool')
        self.git('tag', 'v0.3.1')
        self.commit('fix: handle an empty file')
        self.commit('feat(git): add a toolset flag')
        self.assertEqual(self.run_script(), '0.4.0')

    def test_a_breaking_change_raises_the_major_from_1_0_0(self):
        self.commit('feat: add a tool')
        self.git('tag', 'v1.2.3')
        self.commit('feat!: rename every tool')
        self.assertEqual(self.run_script(), '2.0.0')

    def test_a_breaking_footer_counts_like_a_bang(self):
        self.commit('feat: add a tool')
        self.git('tag', 'v1.2.3')
        self.commit('fix: change the envelope\n\nBREAKING CHANGE: the errors field is renamed')
        self.assertEqual(self.run_script(), '2.0.0')

    def test_a_breaking_change_before_1_0_0_raises_the_minor(self):
        self.commit('feat: add a tool')
        self.git('tag', 'v0.4.2')
        self.commit('feat!: rename every tool')
        self.assertEqual(self.run_script(), '0.5.0')

    def test_only_the_commits_after_the_last_tag_count(self):
        self.commit('feat: add a tool')
        self.git('tag', 'v0.1.0')
        self.commit('feat: add another tool')
        self.git('tag', 'v0.2.0')
        self.commit('fix: correct a message')
        self.assertEqual(self.run_script(), '0.2.1')

    def test_a_message_that_is_not_a_conventional_commit_makes_no_release(self):
        self.commit('feat: add a tool')
        self.git('tag', 'v0.1.0')
        self.commit('Update README.md')
        self.commit('feature: not a known form')
        self.assertEqual(self.run_script(), '')

    def test_the_notes_list_each_releasable_subject_newest_first(self):
        self.commit('feat: add a tool')
        self.git('tag', 'v0.1.0')
        self.commit('fix: handle an empty file')
        self.commit('docs: explain the flags')
        self.commit('feat: add a toolset flag')
        notes = self.repo / 'notes.md'
        self.assertEqual(self.run_script('--notes', str(notes)), '0.2.0')
        self.assertEqual(notes.read_text(encoding='utf-8'),
                         '- feat: add a toolset flag\n- fix: handle an empty file\n')

    def test_no_notes_file_is_written_when_there_is_no_release(self):
        self.commit('docs: explain')
        notes = self.repo / 'notes.md'
        self.assertEqual(self.run_script('--notes', str(notes)), '')
        self.assertFalse(notes.exists())


if __name__ == '__main__':
    unittest.main()
