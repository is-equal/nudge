import { defineRouteMiddleware, type StarlightRouteData } from '@astrojs/starlight/route-data'

import { locales } from '../address.mjs'

type HeadTag = StarlightRouteData['head'][number]

export const onRequest = defineRouteMiddleware(({ locals }) => {
  const route = locals.starlightRoute
  route.head.forEach(removeBackticks)
  setProperty(route.head, 'og:locale', openGraphLocale(route.lang))
  if (route.entry.data.hero) setProperty(route.head, 'og:type', 'website')
  if (route.id === '404') route.head = route.head.filter((tag) => !namesOwnAddress(tag))
  else route.head.push(...otherLocales(route.lang))
})

/** The description of a page can have `code`, and a search engine would show the backticks. */
function removeBackticks({ attrs }: HeadTag) {
  if (attrs && /description$/.test(String(attrs.name ?? attrs.property))) {
    attrs.content = String(attrs.content).replaceAll('`', '')
  }
}

/** Open Graph writes a language as "pt_BR", and Starlight gives "pt-BR". */
function openGraphLocale(lang: string) {
  return lang.replace('-', '_')
}

/** The languages of the translations, for a website that shows a shared link. */
function otherLocales(lang: string): HeadTag[] {
  return Object.values(locales)
    .filter((locale) => locale.lang !== lang)
    .map((locale) => ({ tag: 'meta', attrs: { property: 'og:locale:alternate', content: openGraphLocale(locale.lang) }, content: '' }))
}

function setProperty(head: HeadTag[], property: string, content: string) {
  for (const { attrs } of head) if (attrs?.property === property) attrs.content = content
}

/** The server shows the 404 page at any address, so the page has no address and no translation. */
function namesOwnAddress({ attrs }: HeadTag) {
  return attrs?.rel === 'canonical' || attrs?.rel === 'alternate' || attrs?.property === 'og:url'
}
