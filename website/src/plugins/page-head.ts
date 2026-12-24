import { defineRouteMiddleware, type StarlightRouteData } from '@astrojs/starlight/route-data'

type HeadTag = StarlightRouteData['head'][number]

export const onRequest = defineRouteMiddleware(({ locals }) => {
  const route = locals.starlightRoute
  route.head.forEach(removeBackticks)
  if (route.id === '404') route.head = route.head.filter((tag) => !namesOwnAddress(tag))
})

/** The description of a page can have `code`, and a search engine would show the backticks. */
function removeBackticks({ attrs }: HeadTag) {
  if (attrs && /description$/.test(String(attrs.name ?? attrs.property))) {
    attrs.content = String(attrs.content).replaceAll('`', '')
  }
}

/** The server shows the 404 page at any address, so the page has no address and no translation. */
function namesOwnAddress({ attrs }: HeadTag) {
  return attrs?.rel === 'canonical' || attrs?.rel === 'alternate' || attrs?.property === 'og:url'
}
