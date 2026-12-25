import assert from 'node:assert/strict'
import { test } from 'node:test'
import { textProblems } from './text-problems.mjs'

const site = { site: 'https://example.org', base: '/docs', locales: { root: { lang: 'en' }, es: { lang: 'es' } } }
const page = (address, index = 'llms.txt') => `<link rel="alternate" type="text/markdown" href="/docs/${address}"><link rel="describedby" href="/docs/${index}">`
const baseLine = (folder) => `Base URL: https://example.org/docs/${folder}`
const indexIn = (folder) => (...sections) => ['# nudge', '> A language.', baseLine(folder), 'More about it.', ...sections].join('\n\n') + '\n'
const index = indexIn('')
const spanishIndex = indexIn('es/')
const home = '## Home\n\n- [Home](https://example.org/docs/index.md): Text'
const spanish = '## Inicio\n\nUn resumen.\n\n- [Inicio](https://example.org/docs/es/index.md): Texto\n- [A](https://example.org/docs/es/a/index.md): Texto'
const code = '```text\nrun a\n```'

function problemsOf({ texts = {}, pages = {}, sources = {} } = {}) {
  const files = {
    texts: {
      'index.md': '# Home\n',
      'a/index.md': `# A\n\n[Home](https://example.org/docs/index.md) \`<b>\`\n\n${code}\n`,
      'es/index.md': '# Inicio\n',
      'es/a/index.md': '# A\n',
      'llms.txt': index(home, '## Pages\n\n- [A](https://example.org/docs/a/index.md): Text'),
      'es/llms.txt': spanishIndex(spanish),
      'llms-full.txt': '',
      ...texts,
    },
    pages: {
      'index.html': page('index.md'),
      'a/index.html': page('a/index.md'),
      'es/index.html': page('es/index.md', 'es/llms.txt'),
      'es/a/index.html': page('es/a/index.md', 'es/llms.txt'),
      '404.html': '<meta name="robots" content="noindex">',
      ...pages,
    },
    sources: { 'a.mdx': code, ...sources },
  }
  const present = (group) => new Map(Object.entries(group).filter(([, text]) => text !== undefined))
  return textProblems({ texts: present(files.texts), pages: present(files.pages), sources: present(files.sources) }, site)
}

test('correct files have no problem', () => {
  assert.deepEqual(problemsOf(), [])
})

for (const [rule, files, expected] of [
  ['a page without its Markdown', { texts: { 'es/a/index.md': undefined, 'es/llms.txt': spanishIndex('## Inicio\n\n- [Inicio](https://example.org/docs/es/index.md): Texto') } }, 'es/a/index.md: the page has no Markdown version'],
  ['a Markdown file without a page', { pages: { 'es/a/index.html': undefined } }, 'es/a/index.md: the Markdown version has no page'],
  ['a page that does not link to its Markdown', { pages: { 'a/index.html': page('index.md') } }, 'a/index.md: its page has no link to it'],
  ['a page that links to the index of another language', { pages: { 'es/a/index.html': page('es/a/index.md') } }, 'es/a/index.md: its page has no link to the llms.txt of its language'],
  ['a tag in the text', { texts: { 'es/a/index.md': '# A\n\n<div>b\n' } }, 'es/a/index.md: HTML or JSX in the text: <div>b'],
  ['a code that differs from the page', { sources: { 'a.mdx': '```text\nrun b\n```' } }, 'a/index.md: a block of code of the page is missing or different: "text\\nrun b"'],
  ['a link to a page without Markdown', { texts: { 'es/a/index.md': '[b](https://example.org/docs/es/b/)' } }, 'es/a/index.md: https://example.org/docs/es/b/: no text file has this address'],
  ['a link without the website', { texts: { 'es/a/index.md': '[A](/docs/a/index.md)' } }, 'es/a/index.md: /docs/a/index.md: the link is not a whole address'],
  ['a page that the index forgets', { texts: { 'llms.txt': index(home) } }, 'llms.txt: a/index.md is not there once, with a description'],
  ['an index with a page of another language', { texts: { 'es/llms.txt': spanishIndex(spanish, '## A\n\n- [A](https://example.org/docs/a/index.md): Text') } }, 'es/llms.txt: a/index.md is not a page of this language'],
  ['an index without a summary', { texts: { 'es/llms.txt': `# nudge\n\n${baseLine('es/')}\n\n${spanish}` } }, 'es/llms.txt: it does not start with its only title and a summary after ">"'],
  ['an index with a second title', { texts: { 'es/llms.txt': spanishIndex('# Otro', spanish) } }, 'es/llms.txt: it does not start with its only title and a summary after ">"'],
  ['an index with the base URL of another language', { texts: { 'es/llms.txt': index(spanish) } }, 'es/llms.txt: it has no line "Base URL: https://example.org/docs/es/"'],
  ['a section of an index without links', { texts: { 'es/llms.txt': spanishIndex(spanish, '## Nota\n\nTexto.') } }, 'es/llms.txt: "Nota" is not a title with a list of links'],
  ['a missing file with all the pages', { texts: { 'llms-full.txt': undefined } }, 'llms-full.txt: the file does not exist'],
]) {
  test(`${rule} is a problem`, () => assert.deepEqual(problemsOf(files), [expected]))
}
