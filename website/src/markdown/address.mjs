import { base, locales, site } from '../address.mjs'

const otherLocales = Object.keys(locales).filter((locale) => locale !== 'root')

/** The id of a page is its address without the folder of the website: "", "reference/run", "es/ai". */
export function localeOf(id) {
  return otherLocales.find((locale) => id === locale || id.startsWith(`${locale}/`)) ?? 'root'
}

export function pageAddress(id) {
  return id ? `${base}/${id}/` : `${base}/`
}

/** An address without a file name has its Markdown at "index.md", as https://llmstxt.org says. */
export function markdownAddress(id) {
  return `${pageAddress(id)}index.md`
}

/** entry: the page of Starlight. The dev server gives the 404 page the id of the address that is missing. */
export function hasMarkdown(entry) {
  return !entry.data.head.some(({ attrs }) => attrs?.name === 'robots' && String(attrs.content).includes('noindex'))
}

export function indexAddress(locale) {
  return `${pageAddress(locale === 'root' ? '' : locale)}llms.txt`
}

export const fullAddress = `${base}/llms-full.txt`

/** A text file has whole addresses, because a person can paste it in a chat, away from the website. */
export function wholeAddress(address) {
  return site + address
}

/** The link of a page in its Markdown version: the pages go to their Markdown, and another website stays. */
export function markdownLink(href) {
  const [address, hash] = href.split('#')
  if (!address.startsWith(`${base}/`)) return href
  if (!address.endsWith('/')) return wholeAddress(href)
  const id = address.slice(base.length + 1, -1)
  return wholeAddress(markdownAddress(id)) + (hash ? `#${hash}` : '')
}
