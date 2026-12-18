"""Rules of the docs skill's scripts, checked on small projects in temporary folders."""
import shutil
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

KIT = Path(__file__).resolve().parent.parent
SCRIPTS = KIT / 'skills' / 'docs' / 'scripts'

GOOD_SVG = ('<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 400 200" role="img" '
            'aria-label="Two parts" font-family="Inter, sans-serif">'
            '<title>Parts</title><rect width="400" height="200" rx="16" fill="#FFFFFF"/>'
            '{extra}</svg>')


class DocsCase(unittest.TestCase):
    """A git project with a docs folder."""

    def setUp(self):
        self.root = Path(tempfile.mkdtemp())
        self.addCleanup(shutil.rmtree, self.root)
        subprocess.run(['git', 'init', '-q', str(self.root)], check=True)

    def write(self, name, text):
        path = self.root / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(text, encoding='utf-8')
        return path

    def run_script(self, script, *args):
        return subprocess.run([sys.executable, str(SCRIPTS / script), *args], cwd=self.root,
                              capture_output=True, text=True)


class CheckLinksTest(DocsCase):
    def test_a_link_to_a_missing_page_is_broken(self):
        self.write('docs/index.md', '# Index\n\nSee [the guide](guide.md).\n')
        result = self.run_script('check_links.py')
        self.assertEqual(result.returncode, 1)
        self.assertIn('docs/index.md:3\tguide.md\tmissing file', result.stdout)

    def test_a_link_to_a_missing_anchor_is_broken(self):
        self.write('docs/guide.md', '# Guide\n\n## Install\n')
        self.write('docs/index.md', 'See [it](guide.md#setup) and [ok](guide.md#install).\n')
        result = self.run_script('check_links.py')
        self.assertEqual(result.returncode, 1)
        self.assertIn('guide.md#setup\tmissing anchor', result.stdout)
        self.assertNotIn('guide.md#install', result.stdout)

    def test_every_broken_reference_is_listed_with_no_exception(self):
        self.write('db/V1__init.sql', '-- See docs/schema.md section "Users".\n')
        self.write('docs/.nudge-docs.json', '{"links": {"known": [{"files": "db/V*.sql"}]}}')
        result = self.run_script('check_links.py')
        self.assertEqual(result.returncode, 1)
        self.assertIn('db/V1__init.sql:1\tdocs/schema.md\tmissing path', result.stdout)
        self.assertIn('1 broken', result.stderr)

    def test_section_words_in_another_language_are_a_flag(self):
        self.write('docs/guide.md', '# Guia\n\n## Instalar\n')
        self.write('src/main.py', '# docs/guide.md seção "Sumiu"\n')
        self.assertEqual(self.run_script('check_links.py').returncode, 0)
        result = self.run_script('check_links.py', '--section-words', 'section', 'seção')
        self.assertEqual(result.returncode, 1)
        self.assertIn('missing section', result.stdout)

    def test_a_quoted_section_must_exist(self):
        self.write('docs/guide.md', '# Guide\n\n## Install\n')
        self.write('src/main.py', '# docs/guide.md section "Install"\n# docs/guide.md section "Gone"\n')
        result = self.run_script('check_links.py')
        self.assertEqual(result.returncode, 1)
        self.assertIn('src/main.py:2', result.stdout)
        self.assertNotIn('src/main.py:1', result.stdout)

    def test_a_quoted_argument_after_a_path_is_not_a_section(self):
        self.write('docs/guide.md', '# Guide\n')
        self.write('src/main.py', 'open("docs/guide.md", "r")\nfiles = ["docs/guide.md", "x"]\n')
        self.assertEqual(self.run_script('check_links.py').returncode, 0)

    def test_a_heading_inside_a_tilde_fence_is_no_anchor(self):
        self.write('docs/guide.md', '# Guide\n\n~~~\n## Fake\n~~~\n\nReal\n====\n')
        self.write('docs/index.md', '[a](guide.md#fake) [b](guide.md#real)\n')
        result = self.run_script('check_links.py')
        self.assertIn('guide.md#fake\tmissing anchor', result.stdout)
        self.assertNotIn('guide.md#real', result.stdout)

    def test_an_absolute_docs_folder_finds_pages_by_name(self):
        self.write('docs/area/page.md', '# Page\n')
        self.write('src/c.py', '# see page.md\n')
        result = self.run_script('check_links.py', '--docs', str(self.root.resolve() / 'docs'))
        self.assertEqual(result.returncode, 0, result.stdout)

    def test_the_docs_folder_is_found(self):
        self.write('documentation/index.md', 'See [the guide](guide.md).\n')
        result = self.run_script('check_links.py')
        self.assertIn('documentation/index.md:1\tguide.md\tmissing file', result.stdout)

    def test_the_docs_folder_is_an_argument(self):
        self.write('handbook/index.md', 'See [the guide](guide.md).\n')
        result = self.run_script('check_links.py', '--docs', 'handbook')
        self.assertIn('handbook/index.md:1\tguide.md\tmissing file', result.stdout)


class CheckSvgTest(DocsCase):
    def test_a_clean_file_passes(self):
        svg = self.write('docs/diagrams/a.svg', GOOD_SVG.format(extra=''))
        result = self.run_script('check_svg.py', str(svg))
        self.assertEqual(result.returncode, 0, result.stdout)

    def test_a_script_element_is_forbidden(self):
        svg = self.write('docs/diagrams/a.svg', GOOD_SVG.format(extra='<script>alert(1)</script>'))
        result = self.run_script('check_svg.py', str(svg))
        self.assertEqual(result.returncode, 1)
        self.assertIn('FILE forbidden element <script>', result.stdout)

    def test_the_font_is_a_flag(self):
        svg = self.write('docs/diagrams/a.svg', GOOD_SVG.format(extra=''))
        result = self.run_script('check_svg.py', '--font', 'Hanken Grotesk', str(svg))
        self.assertIn('FILE root font-family does not name Hanken Grotesk', result.stdout)

    def test_a_width_check_can_be_turned_off(self):
        svg = self.write('docs/a.svg', GOOD_SVG.format(extra='').replace('0 0 400 200', '0 0 2000 200'))
        self.assertEqual(self.run_script('check_svg.py', str(svg)).returncode, 1)
        result = self.run_script('check_svg.py', '--max-width', '0', str(svg))
        self.assertEqual(result.returncode, 0, result.stdout)

    def test_two_diagrams_on_one_page_must_not_share_an_id(self):
        marker = '<defs><marker id="x-a"/></defs>'
        self.write('docs/diagrams/a.svg', GOOD_SVG.format(extra=marker))
        self.write('docs/diagrams/b.svg', GOOD_SVG.format(extra=marker))
        self.write('docs/page.md', '![a](diagrams/a.svg)\n![b](diagrams/b.svg)\n')
        result = self.run_script('check_svg.py')
        self.assertEqual(result.returncode, 1)
        self.assertIn("id 'x-a'", result.stdout)


    def test_a_shared_id_is_found_from_an_absolute_path(self):
        marker = '<defs><marker id="x-a"/></defs>'
        svg = self.write('docs/diagrams/a.svg', GOOD_SVG.format(extra=marker))
        self.write('docs/diagrams/b.svg', GOOD_SVG.format(extra=marker))
        self.write('docs/page.md', '![a](diagrams/a.svg)\n![b](diagrams/b.svg)\n')
        result = self.run_script('check_svg.py', str(svg.resolve()))
        self.assertEqual(result.returncode, 1)

    def test_a_file_without_a_view_box_fails(self):
        svg = self.write('docs/a.svg', GOOD_SVG.format(extra='').replace('viewBox="0 0 400 200" ', ''))
        result = self.run_script('check_svg.py', str(svg))
        self.assertIn('FILE root has no valid viewBox', result.stdout)

    def test_relative_sizes_do_not_stop_the_run(self):
        text = GOOD_SVG.format(extra='').replace('width="400" height="200"', 'width="100%" height="100%"')
        svg = self.write('docs/a.svg', text.replace('0 0 400 200', '0,0,400,200'))
        result = self.run_script('check_svg.py', str(svg))
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)

    def test_a_text_on_a_line_is_an_estimate_in_a_small_diagram(self):
        extra = '<path d="M10 100H390" stroke="#000"/><text x="100" y="104">onit</text>'
        svg = self.write('docs/a.svg', GOOD_SVG.format(extra=extra))
        result = self.run_script('check_svg.py', '-v', str(svg))
        self.assertIn("text on a line 'onit'", result.stdout)


class CheckSplitTest(DocsCase):
    def test_a_lost_list_item_is_reported(self):
        original = self.write('orig.md', '## Rules\n\n1. Keep A.\n2. Keep B.\n| X | Y |\n')
        main = self.write('main.md', '## Rules\n\n1. Keep A.\n')
        reference = self.write('ref.md', '| X | Y |\n')
        result = self.run_script('check_split.py', str(original), str(main), str(reference))
        self.assertEqual(result.returncode, 1)
        self.assertEqual(result.stdout.strip(), 'missing: Keep B.')

    def test_moved_items_are_not_lost(self):
        original = self.write('orig.md', '- A\n- B\n')
        main = self.write('main.md', '- A\n')
        reference = self.write('ref.md', '- B\n')
        result = self.run_script('check_split.py', str(original), str(main), str(reference))
        self.assertEqual(result.returncode, 0)


class CountWordsTest(DocsCase):
    PAGE = ('---\ntitle: A page\n---\n# Title words here\n\none two three\n\n'
            '| a | b |\n|---|---|\n| c | d |\n\n```\ncode words\n```\n\n'
            '![alt text words](d.svg)\n\n## {sources}\n\n1. Source words\n')

    def counts(self, *args):
        result = self.run_script('count_words.py', *args)
        line = next(x for x in result.stdout.splitlines() if x.endswith('page.md'))
        return [int(n) for n in line.split()[:3]]

    def test_prose_leaves_out_headings_tables_code_images_and_sources(self):
        self.write('docs/page.md', self.PAGE.format(sources='Sources'))
        prose, table, _ = self.counts('docs/page.md')
        self.assertEqual((prose, table), (3, 4))

    def test_a_page_of_only_tables_is_listed(self):
        self.write('docs/page.md', '| a | b |\n|---|---|\n')
        self.assertEqual(self.counts('docs')[:2], [0, 2])

    def test_the_source_sections_are_a_flag(self):
        self.write('docs/page.md', self.PAGE.format(sources='Fontes'))
        self.assertEqual(self.counts('docs/page.md')[0], 6)
        self.assertEqual(self.counts('--sources', 'Fontes', '--', 'docs')[0], 3)


class ImpactTest(DocsCase):
    def test_a_changed_file_maps_to_the_page_that_names_it(self):
        self.write('docs/sync.md', '# Sync\n\nThe `SyncEngine` sends the outbox.\n')
        self.write('docs/other.md', '# Other\n\nNothing here.\n')
        out = self.root / 'out'
        result = self.run_script('impact.py', '--out', str(out),
                                 '--files', 'app/src/SyncEngine.kt')
        self.assertEqual(result.returncode, 0, result.stderr)
        report = (out / 'impact.md').read_text(encoding='utf-8')
        self.assertIn('`docs/sync.md`', report)
        self.assertNotIn('other.md', report)

    def test_a_new_file_in_the_worktree_maps_to_its_page(self):
        self.write('docs/sync.md', '# Sync\n\nThe `SyncEngine` sends the outbox.\n')
        subprocess.run(['git', 'add', 'docs'], cwd=self.root, check=True)
        self.write('app/SyncEngine.kt', 'class SyncEngine\n')
        out = self.root.parent / (self.root.name + '-out')
        self.addCleanup(shutil.rmtree, out, True)
        result = self.run_script('impact.py', '--out', str(out), '--diff', 'worktree')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn('`docs/sync.md`', (out / 'impact.md').read_text(encoding='utf-8'))

    def test_a_critical_rule_that_names_the_part_is_listed(self):
        self.write('docs/sync.md', '# Sync\n\n## Critical rules\n\n| ID | Rule |\n|---|---|\n'
                                   '| SY1 | SyncEngine retries. |\n| SY2 | Other. |\n')
        out = self.root / 'out'
        self.run_script('impact.py', '--out', str(out), '--terms', 'SyncEngine')
        report = (out / 'impact.md').read_text(encoding='utf-8')
        self.assertIn('| `docs/sync.md` | SyncEngine | SY1 |', report)

    def test_a_generic_term_is_no_match(self):
        self.write('docs/sync.md', '# Sync\n\nThe lojinha app sends the outbox.\n')
        out = self.root / 'out'
        args = ['impact.py', '--out', str(out), '--files', 'app/src/Lojinha.kt']
        self.assertIn('1 pages', self.run_script(*args).stdout)
        self.assertIn('0 pages', self.run_script(*args, '--generic', 'lojinha').stdout)


if __name__ == '__main__':
    unittest.main()
