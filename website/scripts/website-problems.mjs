import { readdirSync, readFileSync } from 'node:fs'
import { join, sep } from 'node:path'
import { attributesOf, decode } from '../src/markdown/html-tree.mjs'

const minimumText = 80
const errorPage = '404.html'

/** Examines the built website in the folder "dist" and gives one line of text for each problem. */
export function checkWebsite({ dist, site, base, locales, sidebar }) {
  const files = new Set(listFiles(dist))
  const pages = new Map([...files].filter((path) => path.endsWith('.html')).map((path) => [path, readPage(dist, path)]))
  const otherLocales = Object.keys(locales).filter((locale) => locale !== 'root')
  const built = { dist, files, pages, locales, otherLocales, root: `${site}${base}/` }
  const problems = [
    ...brokenAddresses(built),
    ...missingTranslations(built),
    ...missingFromSidebar(built, sidebar),
    ...badPages(built),
    ...missingMenu(built),
    ...wrongLanguageLinks(built),
    ...sitemapProblems(built),
  ]
  return { pageCount: pages.size, problems }
}

function listFiles(folder) {
  return readdirSync(folder, { recursive: true }).map((path) => path.split(sep).join('/'))
}

function readPage(dist, path) {
  const html = readFileSync(join(dist, path), 'utf8').replace(/(<(script|style)\b[^>]*>)[\s\S]*?<\/\2>|<!--[\s\S]*?-->/g, '$1')
  const main = html.match(/<main[\s\S]*<\/main>/)?.[0] ?? ''
  const tags = [...html.matchAll(/<([a-z][\w-]*)((?:"[^"]*"|'[^']*'|[^"'>])*)>/gi)].map(([, name, text]) => ({
    name: name.toLowerCase(),
    ...attributesOf(text),
  }))
  return {
    tags,
    ids: new Set(tags.map(({ id }) => id).filter(Boolean)),
    title: textOf(main.match(/<h1[\s>][\s\S]*?<\/h1>/)?.[0] ?? ''),
    text: textOf(main),
  }
}

function textOf(html) {
  return html.replace(/<[^>]+>/g, ' ').replace(/\s+/g, ' ').trim()
}

function brokenAddresses(built) {
  const found = new Set()
  for (const [path, { tags }] of built.pages) {
    // The language picker of the 404 page has no page to open. The text of the page links to each home.
    const checked = path === errorPage ? tags.filter(({ name }) => name !== 'option') : tags
    for (const { address, isLink, hreflang } of checked.flatMap(addressesOf)) {
      const problem = addressProblem(built, path, address, { isLink, hreflang })
      if (problem) found.add(`${path}: ${address || '(empty)'}: ${problem}`)
    }
  }
  return [...found]
}

/** The addresses that a tag opens or loads. isLink: a reader follows it, so it stays in the language, or its hreflang names the other one. */
function addressesOf(tag) {
  const isShareImage = ['og:image', 'twitter:image'].includes(tag.property ?? tag.name)
  if (tag.name === 'a' && tag.href !== undefined) return [{ address: tag.href, isLink: true, hreflang: tag.hreflang }]
  // The language picker is a select, and the value of each option is a page.
  if (tag.name === 'option' && tag.value?.startsWith('/')) return [{ address: tag.value }]
  if (tag.name === 'link' && !['canonical', 'alternate'].includes(tag.rel)) return [{ address: tag.href ?? '' }]
  if (isShareImage) return [{ address: tag.content }]
  const sources = tag.srcset?.split(',').map((source) => source.trim().split(' ')[0]) ?? []
  return [tag.src, ...sources].filter((address) => address !== undefined).map((address) => ({ address }))
}

function addressProblem(built, from, address, { isLink, hreflang }) {
  if (address === '') return 'the address is empty'
  const url = URL.parse(address, addressOf(built, from))
  const path = url && decodePath(url.pathname)
  const anchor = url && decodePath(url.hash.slice(1))
  if (path === undefined || anchor === undefined) return 'the address is not valid'
  const root = new URL(built.root)
  if (url.origin !== root.origin) return undefined
  if (from === errorPage && !/^(\/|#|https?:)/.test(address)) return 'the 404 page opens at any depth, so the address must start with /'
  if (!path.startsWith(root.pathname)) return `the address leaves ${root.pathname}`

  const file = path.slice(root.pathname.length)
  const locale = localeOf(built, file)
  const changesLanguage = locale !== localeOf(built, from) && hreflang !== built.locales[locale].lang
  if (isLink && from !== errorPage && changesLanguage) return 'the link goes to another language'
  const target = file === '' || file.endsWith('/') ? `${file}index.html` : file
  if (!built.pages.has(target)) return missingFileProblem(built, file)
  if (anchor && anchor !== '_top' && !built.pages.get(target).ids.has(anchor)) return `the page has no #${anchor}`
  return undefined
}

function missingFileProblem({ files, pages }, file) {
  if (pages.has(`${file}/index.html`)) return 'the address of a page ends with /'
  if (files.has(file) && /\.\w+$/.test(file)) return undefined
  return 'the page or file does not exist'
}

function decodePath(text) {
  try {
    return decodeURIComponent(text)
  } catch {
    return undefined
  }
}

function addressOf({ root }, path) {
  return root + path.replace(/index\.html$/, '')
}

function localeOf({ otherLocales }, path) {
  return otherLocales.find((locale) => path.startsWith(`${locale}/`)) ?? 'root'
}

function withoutLocale(built, path) {
  const locale = localeOf(built, path)
  return locale === 'root' ? path : path.slice(locale.length + 1)
}

function pathIn(locale, path) {
  return locale === 'root' ? path : `${locale}/${path}`
}

function contentPages({ pages }) {
  return [...pages.keys()].filter((path) => path !== errorPage)
}

function missingTranslations(built) {
  const paths = new Set(contentPages(built).map((path) => withoutLocale(built, path)))
  const missing = [...paths].flatMap((path) =>
    Object.keys(built.locales)
      .filter((locale) => !built.pages.has(pathIn(locale, path)))
      .map((locale) => `${path}: no page in "${built.locales[locale].lang}"`),
  )
  // Starlight fills a missing translation with the page in the default language.
  const filled = contentPages(built).filter((path) => {
    const main = built.pages.get(path).tags.find(({ name }) => name === 'main')
    return main?.lang !== built.locales[localeOf(built, path)].lang
  })
  return [...missing, ...filled.map((path) => `${path}: the page is not translated`)]
}

function missingFromSidebar(built, sidebar) {
  const listed = new Set(slugsOf(sidebar).map((slug) => `${slug}/index.html`))
  return contentPages(built)
    .filter((path) => localeOf(built, path) === 'root' && path !== 'index.html' && !listed.has(path))
    .map((path) => `${path}: the page is not in src/sidebar.mjs`)
}

function slugsOf(items) {
  return items.flatMap((item) => (typeof item === 'string' ? [item] : item.items ? slugsOf(item.items) : [item.slug]))
}

function badPages({ pages }) {
  return [...pages].flatMap(([path, { title, text }]) => [
    ...(title ? [] : [`${path}: the page has no h1`]),
    ...(text.length < minimumText ? [`${path}: the page is empty`] : []),
  ])
}

/** On a phone, the menu is the only way to the other parts of the website, so the pages without a list need it too. */
function missingMenu({ pages }) {
  const hasMenu = ({ tags, ids }) => tags.some(({ name, popovertarget }) => name === 'button' && ids.has(popovertarget))
  return [...pages].filter(([, page]) => !hasMenu(page)).map(([path]) => `${path}: the page has no menu button for a phone`)
}

/** A search engine ignores the languages of a page if one of them does not point back. */
function wrongLanguageLinks(built) {
  return contentPages(built).flatMap((path) => {
    // text-problems.mjs checks the link to the Markdown version.
    const links = built.pages.get(path).tags.filter(({ name, type }) => name === 'link' && type !== 'text/markdown')
    const page = withoutLocale(built, path)
    const expected = [
      ['canonical', addressOf(built, path)],
      ...Object.entries(built.locales).map(([locale, { lang }]) => [lang, addressOf(built, pathIn(locale, page))]),
      ['x-default', addressOf(built, page)],
    ]
    const found = links.filter(({ rel }) => ['canonical', 'alternate'].includes(rel)).map(({ hreflang, href }) => [hreflang ?? 'canonical', href])
    return difference(expected.map(String), found.map(String)).map((text) => `${path}: head: ${text}`)
  })
}

function sitemapProblems(built) {
  if (!built.files.has('sitemap-index.xml')) return ['sitemap-index.xml: the file does not exist']
  const maps = locations(built, 'sitemap-index.xml').map((address) => address.replace(built.root, ''))
  const missing = maps.filter((path) => !built.files.has(path))
  if (missing.length > 0) return missing.map((path) => `sitemap-index.xml: ${path} does not exist`)
  const expected = contentPages(built).map((path) => addressOf(built, path))
  const found = maps.flatMap((path) => locations(built, path))
  return difference(expected, found).map((text) => `sitemap: ${text}`)
}

function locations({ dist }, path) {
  return [...readFileSync(join(dist, path), 'utf8').matchAll(/<loc>([^<]*)<\/loc>/g)].map((match) => decode(match[1]))
}

function difference(expected, found) {
  return [
    ...expected.filter((item) => !found.includes(item)).map((item) => `${item} is missing`),
    ...found.filter((item) => !expected.includes(item)).map((item) => `${item} is wrong`),
  ]
}
