import { globSync, readFileSync, writeFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { base, locales } from '../address.mjs'
import { fullAddress, indexAddress, markdownAddress, pageAddress } from './address.mjs'
import { fullFile, indexFile, readTextPage } from './text-files.mjs'

/** Writes the Markdown of each page, llms.txt and llms-full.txt from the HTML, for the AI models. */
export function markdownFiles({ sidebar }) {
  return {
    name: 'nudge-markdown-files',
    hooks: {
      'astro:build:done': ({ dir, logger }) => {
        const dist = fileURLToPath(dir)
        const pages = new Map(
          globSync('**/index.html', { cwd: dist })
            .map((path) => path.replaceAll('\\', '/').replace(/\/?index\.html$/, ''))
            .map((id) => [id, readTextPage(id, readFileSync(`${dist}${id && `${id}/`}index.html`, 'utf8'))])
            .filter(([, page]) => page),
        )
        const files = textFiles(pages, sidebar)
        for (const [address, text] of files) writeFileSync(dist + address.slice(base.length + 1), text)
        logger.info(`${files.length} text files for the AI models`)
      },
      'astro:server:setup': ({ server }) => {
        server.middlewares.use(async (request, response, next) => {
          // Astro already took the folder of the website out of the address.
          const address = base + request.url.split('?')[0]
          if (!/\.(md|txt)$/.test(address)) return next()
          try {
            const text = await devFile(address, new URL(server.resolvedUrls.local[0]).origin, sidebar)
            if (text === undefined) return next()
            response.setHeader('content-type', `text/${address.endsWith('.md') ? 'markdown' : 'plain'}; charset=utf-8`)
            response.end(text)
          } catch (error) {
            next(error)
          }
        })
      },
    },
  }
}

function textFiles(pages, sidebar) {
  return [
    ...[...pages.values()].map(({ id, markdown }) => [markdownAddress(id), markdown]),
    ...Object.keys(locales).map((locale) => [indexAddress(locale), indexFile(locale, pages, sidebar)]),
    [fullAddress, fullFile(pages, sidebar)],
  ]
}

/** The dev server has no built HTML, so each file asks the server for the pages that it needs. */
async function devFile(address, origin, sidebar) {
  const readPage = async (id) => {
    const response = await fetch(origin + pageAddress(id))
    return response.ok ? readTextPage(id, await response.text()) : undefined
  }
  if (address.endsWith('.md')) {
    const id = address.slice(base.length + 1).replace(/\/?index\.md$/, '')
    return markdownAddress(id) === address ? (await readPage(id))?.markdown : undefined
  }
  const locale = address === fullAddress ? 'root' : Object.keys(locales).find((name) => indexAddress(name) === address)
  if (!locale) return undefined
  const prefix = locale === 'root' ? '' : `${locale}/`
  const pages = new Map()
  for (const id of [prefix.slice(0, -1), ...slugsOf(sidebar).map((slug) => prefix + slug)]) pages.set(id, await readPage(id))
  return address === fullAddress ? fullFile(pages, sidebar) : indexFile(locale, pages, sidebar)
}

function slugsOf(items) {
  return items.flatMap((item) => (typeof item === 'string' ? [item] : item.items ? slugsOf(item.items) : [item.slug]))
}
