// Where the website lives on GitHub Pages, and its languages. The build and scripts/check-links.mjs use both.
export const site = 'https://is-equal.github.io'
export const base = '/nudge'

export const locales = {
  root: { label: 'English', lang: 'en' },
  'pt-br': { label: 'Português (BR)', lang: 'pt-BR' },
  // The Spanish is of Latin America. A search engine and the sitemap accept "es", not "es-419".
  es: { label: 'Español (LatAm)', lang: 'es' },
}
