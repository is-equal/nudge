// src/pages/404.astro copies this file into the page, so it has no import.
const longestAddress = 60
const mostMistakes = 2

/** The language that starts the path "es/learn/1", or "root". */
export function localeOfPath(path, locales) {
  return locales.find((locale) => locale !== 'root' && (path === locale || path.startsWith(`${locale}/`))) ?? 'root'
}

/**
 * The address that the person asked for, without the folder of the website: "es/lern/1". It comes from
 * outside, so it loses the signs that do not show or that turn the text around.
 */
export function askedPath(pathname, base) {
  const path = decoded(pathname).replace(/[\p{C}\p{Zl}\p{Zp}]/gu, '')
  return (path.startsWith(`${base}/`) ? path.slice(base.length) : path).replace(/^\/+|\/+$/g, '')
}

function decoded(text) {
  try {
    return decodeURIComponent(text)
  } catch {
    return text
  }
}

export function shortened(path) {
  const letters = [...path]
  return letters.length > longestAddress ? `${letters.slice(0, longestAddress).join('')}…` : path
}

/**
 * The page whose address is almost the one that the person wrote, or undefined. slugs: the addresses in
 * English. The language of the path goes first, because a mistake in the rest is more common.
 */
export function closestPage(path, slugs, locales) {
  const asked = path.toLowerCase().replace(/(\/index)?\.(html?|md)$/, '')
  const locale = localeOfPath(asked, locales)
  const pagesOf = (name) => (name === 'root' ? slugs : [name, ...slugs.map((slug) => `${name}/${slug}`)])
  const others = locales.filter((name) => name !== locale)
  // The name of the language is right, so it does not make a longer address with room for more mistakes.
  const prefix = locale === 'root' ? '' : `${locale}/`
  return closest(asked, pagesOf(locale), prefix.length) ?? closest(asked, others.flatMap(pagesOf), 0)
}

function closest(asked, pages, sureLetters) {
  const limit = Math.min(mostMistakes, Math.floor((asked.length - sureLetters) / 3))
  let best
  let fewest = limit + 1
  for (const page of pages) {
    // The rest of a long address costs time and changes nothing.
    if (Math.abs(page.length - asked.length) >= fewest) continue
    const count = mistakes(asked, page)
    if (count < fewest) [best, fewest] = [page, count]
  }
  return best
}

/** How many letters to add, take out or change to go from one text to the other. */
function mistakes(from, to) {
  let row = Array.from({ length: to.length + 1 }, (_, index) => index)
  for (let line = 1; line <= from.length; line++) {
    const next = [line]
    for (let column = 1; column <= to.length; column++) {
      const change = row[column - 1] + (from[line - 1] === to[column - 1] ? 0 : 1)
      next.push(Math.min(change, row[column] + 1, next[column - 1] + 1))
    }
    row = next
  }
  return row[to.length]
}
