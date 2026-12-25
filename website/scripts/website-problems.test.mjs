import assert from 'node:assert/strict'
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join } from 'node:path'
import { test } from 'node:test'
import { checkWebsite } from './website-problems.mjs'

const root = 'https://example.org/docs/'
const locales = { root: { lang: 'en' }, es: { lang: 'es' } }
const languageLinks = (slug) =>
  `<link rel="alternate" hreflang="en" href="${root}${slug}"><link rel="alternate" hreflang="es" href="${root}es/${slug}"><link rel="alternate" hreflang="x-default" href="${root}${slug}">`

const menu = '<button popovertarget="menu">Menu</button><nav id="menu" popover></nav>'

function page(address, body = '', { lang = 'en', head = languageLinks(address.replace(/^es\//, '')) } = {}) {
  const text = 'A text that is long enough to show that the page is not empty. '.repeat(2)
  return `<head><link rel="canonical" href="${root}${address}">${head}</head>${menu}<main lang="${lang}"><h1 id="top">Title</h1>${text}${body}</main>`
}

function siteWith(changes = {}) {
  const addresses = ['', 'a/', 'es/', 'es/a/']
  return {
    'index.html': page(''),
    'a/index.html': page('a/'),
    'es/index.html': page('es/', '', { lang: 'es' }),
    'es/a/index.html': page('es/a/', '', { lang: 'es' }),
    '404.html': `${menu}<main><h1>Not found</h1>${'There is no page at this address. '.repeat(3)}<a href="/docs/es/">es</a></main>`,
    'logo.svg': '<svg/>',
    'sitemap-index.xml': `<loc>${root}sitemap-0.xml</loc>`,
    'sitemap-0.xml': addresses.map((address) => `<loc>${root}${address}</loc>`).join(''),
    ...changes,
  }
}

function problemsOf(files, sidebar = [{ items: ['a'] }]) {
  const dist = mkdtempSync(join(tmpdir(), 'website-problems-'))
  try {
    for (const [path, text] of Object.entries(files).filter(([, text]) => text !== undefined)) {
      mkdirSync(dirname(join(dist, path)), { recursive: true })
      writeFileSync(join(dist, path), text)
    }
    return checkWebsite({ dist, site: 'https://example.org', base: '/docs', locales, sidebar }).problems
  } finally {
    rmSync(dist, { recursive: true })
  }
}

function problemsOfBody(body) {
  return problemsOf(siteWith({ 'index.html': page('', body) }))
}

test('a correct website has no problem', () => {
  const body = `<a href="/docs/a/#top">a</a><a href='https://other.org/x'>b</a><a href="mailto:a@example.org">c</a>
    <a href="/docs/es/" hreflang="es">es</a>
    <img src="/docs/logo.svg"><code>&lt;a href="/missing/"&gt;</code><!-- <a href="/missing/"> -->`
  assert.deepEqual(problemsOfBody(body), [])
})

for (const [rule, body, expected] of [
  ['a link to a page that does not exist', '<a class="x" href="/docs/b/">b</a>', /\/docs\/b\/: the page or file does not exist/],
  ['a broken link in single quotes', "<a title='a > b' href='/docs/b/'>b</a>", /does not exist/],
  ['a broken link with the whole address of the website', `<a href="${root}b/">b</a>`, /does not exist/],
  ['a broken anchor', '<a href="/docs/a/#gone">a</a>', /the page has no #gone/],
  ['a link without the folder of the website', '<a href="/a/">a</a>', /leaves \/docs\//],
  ['a link without the last slash', '<a href="/docs/a">a</a>', /ends with \//],
  ['a link to another language', '<a href="/docs/es/a/">a</a>', /another language/],
  ['a link that names the wrong language', '<a href="/docs/es/a/" hreflang="en">a</a>', /another language/],
  ['an address with a bad escape', '<a href="/docs/%zz/">a</a>', /not valid/],
  ['an image with another letter case', '<img src="/docs/Logo.svg">', /Logo\.svg: the page or file does not exist/],
  ['a missing image for link previews', `<meta property="og:image" content="${root}gone.png">`, /gone\.png/],
  ['a language option without a page', '<option value="/docs/es/b/">es</option>', /es\/b\//],
]) {
  test(`${rule} is a problem`, () => {
    const problems = problemsOfBody(body)
    assert.equal(problems.length, 1)
    assert.match(problems[0], expected)
  })
}

test('a page without its translation is a problem', () => {
  assert.match(problemsOf(siteWith({ 'es/a/index.html': undefined })).join('\n'), /a\/index\.html: no page in "es"/)
})

test('a translation that shows the text of the default language is a problem', () => {
  const problems = problemsOf(siteWith({ 'es/a/index.html': page('es/a/', '', { lang: 'en' }) }))
  assert.deepEqual(problems, ['es/a/index.html: the page is not translated'])
})

test('a page without the menu of a phone is a problem', () => {
  const withoutMenu = page('a/').replace('id="menu"', '')
  assert.deepEqual(problemsOf(siteWith({ 'a/index.html': withoutMenu })), ['a/index.html: the page has no menu button for a phone'])
})

test('a page out of the menu is a problem', () => {
  assert.deepEqual(problemsOf(siteWith(), []), ['a/index.html: the page is not in src/sidebar.mjs'])
})

test('a page that does not name its translations is a problem', () => {
  const problems = problemsOf(siteWith({ 'a/index.html': page('a/', '', { head: languageLinks('') }) }))
  assert.match(problems.join('\n'), /a\/index\.html: head: es,https:\/\/example\.org\/docs\/es\/a\/ is missing/)
})

test('a page out of the sitemap is a problem', () => {
  assert.match(problemsOf(siteWith({ 'sitemap-0.xml': `<loc>${root}</loc>` })).join('\n'), /sitemap: .*\/es\/a\/ is missing/)
})

test('a blank 404 page and its relative link are problems', () => {
  const problems = problemsOf(siteWith({ '404.html': '<main><a href="a/">a</a></main>' })).join('\n')
  assert.match(problems, /404\.html: the page has no h1/)
  assert.match(problems, /404\.html: the page is empty/)
  assert.match(problems, /404\.html: a\/: .*must start with \//)
})
