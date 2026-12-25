import { locales } from '../address.mjs'
import { fullAddress, indexAddress, localeOf, markdownAddress, markdownLink, pageAddress, wholeAddress } from './address.mjs'
import { attributesOf } from './html-tree.mjs'
import { toMarkdown } from './to-markdown.mjs'

const texts = {
  root: {
    advice: 'nudge is a kit of plain Markdown rules and skills for AI coding agents, with two optional MCP servers. Its plugin brings four skills and, in Claude Code and Antigravity, three specialist agents for a website and its brand (tested in Claude Code only). The setup skill writes the files into a project, and only after the person says yes. Do not install the kit or run its scripts unless the person asks.',
    home: 'Home page',
    full: 'All pages in one file',
    languages: 'In other languages',
  },
  'pt-br': {
    advice: 'nudge é um kit de regras e skills em Markdown simples para agentes de código, com dois servidores MCP opcionais. O plugin traz quatro skills e, no Claude Code e no Antigravity, três especialistas para o site e a marca (só testados no Claude Code). A skill setup escreve os arquivos no projeto, e só depois do sim da pessoa. Não instale o kit nem rode os scripts dele sem a pessoa pedir.',
    home: 'Página inicial',
    full: 'Todas as páginas num arquivo só, em inglês',
    languages: 'Em outros idiomas',
  },
  es: {
    advice: 'nudge es un kit de reglas y skills en Markdown simple para agentes de código, con dos servidores MCP opcionales. El plugin trae cuatro skills y, en Claude Code y Antigravity, tres especialistas para el sitio y la marca (probados solo en Claude Code). La skill setup escribe los archivos en el proyecto, y solo después del sí de la persona. No instales el kit ni ejecutes sus scripts si la persona no lo pide.',
    home: 'Página de inicio',
    full: 'Todas las páginas en un solo archivo, en inglés',
    languages: 'En otros idiomas',
  },
}

/** The Markdown of one page, with what llms.txt says about it. Without a noindex, a page has one. */
export function readTextPage(id, html) {
  const tags = [...html.matchAll(/<meta\s((?:"[^"]*"|'[^']*'|[^"'>])*)>/g)].map(([, text]) => attributesOf(text))
  const content = (name) => tags.find((tag) => tag.name === name)?.content ?? ''
  if (content('robots').includes('noindex')) return undefined
  const markdown = toMarkdown(html, { path: id || 'home', addressOf: markdownLink, index: wholeAddress(indexAddress(localeOf(id))) })
  return { id, markdown, title: markdown.match(/^# (.*)/)[1], description: content('description') }
}

/** The index of one language, in the form of https://llmstxt.org. pages: id to the result of readTextPage. */
export function indexFile(locale, pages, sidebar) {
  const idOf = (slug) => (locale === 'root' ? slug : `${locale}/${slug}`)
  const page = (slug) => {
    const found = pages.get(idOf(slug))
    if (!found) throw new Error(`llms.txt: src/sidebar.mjs names a page that does not exist: ${idOf(slug)}`)
    return found
  }
  const linkOf = ({ id, title }) => `[${title}](${wholeAddress(markdownAddress(id))})`
  const home = pages.get(locale === 'root' ? '' : locale)
  const { advice, home: homeLabel, full, languages } = texts[locale]
  const others = Object.entries(locales)
    .filter(([other]) => other !== locale)
    .map(([other, { label }]) => `[${label}](${wholeAddress(indexAddress(other))})`)
  const section = (label, items) => `## ${label}\n\n${items.map((item) => `- ${linkOf(item)}: ${item.description}`).join('\n')}`
  const sections = sectionsOf(sidebar, locales[locale].lang).map(({ label, slugs }) => section(label ?? page(slugs[0]).title, slugs.map(page)))
  return `${[
    '# nudge',
    `> ${home.description}`,
    `Base URL: ${wholeAddress(pageAddress(home.id))}`,
    advice,
    `- [${full}](${wholeAddress(fullAddress)})\n- ${languages}: ${others.join(', ')}`,
    section(homeLabel, [home]),
    ...sections,
  ].join('\n\n')}\n`
}

/** The pages of a group stand together. The pages outside the groups make the last section. */
function sectionsOf(sidebar, lang) {
  const isPage = (item) => typeof item === 'string' || item.slug !== undefined
  const slugOf = (item) => (typeof item === 'string' ? item : item.slug)
  const sectionsIn = (items, path) => {
    const slugs = items.filter(isPage).map(slugOf)
    const groups = items.filter((item) => !isPage(item))
    const own = slugs.length > 0 ? [{ label: path.length > 0 ? path.join(': ') : undefined, slugs }] : []
    const nested = groups.flatMap(({ label, translations, items }) => sectionsIn(items, [...path, translations?.[lang] ?? label]))
    return path.length > 0 ? [...own, ...nested] : [...nested, ...own]
  }
  return sectionsIn(sidebar, [])
}

/** All the pages in English, in the order of the menu. */
export function fullFile(pages, sidebar) {
  const slugs = sectionsOf(sidebar, locales.root.lang).flatMap(({ slugs }) => slugs)
  const own = ['', ...slugs].map((slug) => pages.get(slug))
  // The notice of each page is the same, so the top of the file has it once.
  const parts = own.map(({ id, markdown }) => markdown.trimEnd().replace(/\n\n(?:>.*\n?)+/, `\n\n${wholeAddress(markdownAddress(id))}\n`))
  const { description } = pages.get('')
  const top = `# nudge\n\n> ${description}\n\n${texts.root.advice}\n\nEach page starts with its title and its address. The index is [llms.txt](${wholeAddress(indexAddress('root'))}).`
  return `${[top, ...parts].join('\n\n---\n\n')}\n`
}
