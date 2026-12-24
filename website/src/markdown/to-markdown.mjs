import { descendants, hasClass, parseHtml, textOf } from './html-tree.mjs'

const texts = {
  en: { allPages: 'All pages' },
  'pt-BR': { allPages: 'Todas as páginas' },
  es: { allPages: 'Todas las páginas' },
}

// What only a browser uses.
const skippedTags = new Set(['script', 'style', 'link', 'noscript', 'svg', 'button', 'nav', 'footer', 'i', 'nudge-copy-markdown'])
const skippedClasses = ['sl-anchor-link', 'copy', 'fold']
const inlineTags = new Set(['a', 'code', 'strong', 'b', 'em', 'mark', 'span', 'time', 'br'])

const blockRules = {
  main: blocks,
  div: blocks,
  section: sectionBlocks,
  details: blocks,
  summary: (node, page) => [`**${inline(node, page)}**`],
  dl: blocks,
  dt: (node, page) => [`**${inline(node, page)}**`],
  dd: blocks,
  p: (node, page) => paragraph(node.children, page),
  figure: codeBlock,
  ul: (node, page) => list(node, page, () => '- '),
  ol: (node, page) => list(node, page, (item, index) => `${index + 1}. `),
  table,
  // The picture says in words what it shows, and its script only moves the blocks.
  'nudge-drift': blocks,
  ...Object.fromEntries([1, 2, 3, 4].map((level) => [`h${level}`, (node, page) => [heading(node, page, level)]])),
}

/**
 * The Markdown of a page of the website, from its HTML: the page has all its texts there, whatever
 * component wrote them. addressOf gives the new address of each link, and index is the address of llms.txt.
 */
export function toMarkdown(html, { path, addressOf, index }) {
  try {
    const main = parseHtml(html.match(/<main[\s\S]*<\/main>/)?.[0] ?? '').children[0]
    if (!main) throw new Error('the page has no <main>')
    const page = { addressOf, texts: texts[main.attributes.lang] }
    if (!page.texts) throw new Error(`no texts for the language "${main.attributes.lang}"`)
    const [title, ...content] = blocks(main, page)
    const notice = `> ${page.texts.allPages}: [llms.txt](${index})`
    return `${[title, notice, ...content].join('\n\n')}\n`
  } catch (error) {
    throw new Error(`${path}: Markdown version: ${error.message}`)
  }
}

/** The note under the footer is on every page. */
function isNotice(node) {
  return node.name === 'p' && 'data-pagefind-ignore' in node.attributes
}

function isSkipped(node) {
  if (typeof node === 'string') return false
  const { hidden, 'aria-hidden': ariaHidden } = node.attributes
  return skippedTags.has(node.name) || hidden !== undefined || ariaHidden === 'true' || skippedClasses.some((name) => hasClass(node, name)) || isNotice(node)
}

const visible = (node) => node.children.filter((child) => !isSkipped(child))
const isInline = (node) => typeof node === 'string' || inlineTags.has(node.name)

function blocks(node, page) {
  const result = []
  let line = []
  const endLine = () => {
    result.push(...paragraph(line, page))
    line = []
  }
  for (const child of visible(node)) {
    if (isInline(child)) {
      line.push(child)
      continue
    }
    endLine()
    const rule = Object.hasOwn(blockRules, child.name) && blockRules[child.name]
    if (!rule) throw noRule(child)
    result.push(...rule(child, page))
  }
  endLine()
  return result
}

function noRule({ name, attributes }) {
  const classes = attributes.class ? ` class="${attributes.class}"` : ''
  return new Error(`no rule for <${name}${classes}>. Say in src/markdown/to-markdown.mjs what it becomes, or that it is skipped.`)
}

function paragraph(nodes, page) {
  const text = inlineOf(nodes, page).trim().replace(/^\((\[[^\]]*\]\([^)]*\))\)$/, '$1')
  return text ? [text.replace(/^([-+#>]|\d+\.)(?=\s)/, '\\$1')] : []
}

function heading(node, page, level) {
  return `${'#'.repeat(level)} ${inline(node, page)}`
}

function sectionBlocks(node, page) {
  const label = node.attributes['aria-label']
  return [...(label ? [`**${label}**`] : []), ...blocks(node, page)]
}

function codeBlock(node) {
  const pre = descendants(node).find(({ name }) => name === 'pre')
  return [fence(codeLines(node).join('\n'), pre.attributes['data-language'])]
}

function codeLines(node) {
  return descendants(node)
    .filter((child) => hasClass(child, 'ec-line'))
    .map((line) => textOf(line).replace(/\n$/, ''))
}

function fence(code, language) {
  const marks = '`'.repeat(Math.max(3, longestTicks(code) + 1))
  return `${marks}${language}\n${code}\n${marks}`
}

function longestTicks(text) {
  return Math.max(0, ...(text.match(/`+/g) ?? []).map(({ length }) => length))
}

function list(node, page, markOf) {
  const items = visible(node).filter(({ name }) => name === 'li')
  // An item with a title is a part of the page, and its title comes first.
  if (items.some(titleOf)) {
    return items.flatMap((item) => {
      const title = titleOf(item)
      return [...blocks({ children: [title] }, page), ...blocks({ children: item.children.filter((child) => child !== title) }, page)]
    })
  }
  const parts = items.map((item) => itemBlocks(item, page))
  const isShort = parts.every((part) => part.length <= 1 || part.slice(1).every((block) => /^(- |\d+\. )/.test(block)))
  const written = items.map((item, index) => {
    const mark = markOf(item, index)
    const indent = ' '.repeat(mark.startsWith('-') ? 2 : mark.length)
    return mark + parts[index].join(isShort ? '\n' : '\n\n').replace(/\n(?=[^\n])/g, `\n${indent}`)
  })
  return [written.join(isShort ? '\n' : '\n\n')]
}

function titleOf(item) {
  return item.children.find(({ name }) => /^h\d$/.test(name))
}

function itemBlocks(item, page) {
  return blocks(item, page)
}

function table(node, page) {
  const rows = descendants(node)
    .filter(({ name }) => name === 'tr')
    .map((row) => visible(row).filter(({ name }) => name === 'td' || name === 'th'))
    .map((cells) => cells.map((cell) => inline(cell, page).replaceAll('|', '\\|')))
  const [head, ...body] = rows
  const row = (cells) => `| ${cells.join(' | ')} |`
  return [[row(head), row(head.map(() => '---')), ...body.map(row)].join('\n')]
}

function inline(node, page) {
  return inlineOf(visible(node), page).trim()
}

function inlineOf(nodes, page) {
  return nodes
    .filter((node) => !isSkipped(node))
    .map((node) => inlineText(node, page))
    .reduce((text, part) => text + (/\s$/.test(text) ? part.trimStart() : part), '')
}

function inlineText(node, page) {
  if (typeof node === 'string') return escaped(node.replace(/\s+/g, ' '))
  switch (node.name) {
    case 'a':
      return link(node, page)
    case 'code':
      return codeText(textOf(node))
    case 'strong':
    case 'b':
      return `**${inline(node, page)}**`
    case 'em':
      return `*${inline(node, page)}*`
    case 'br':
      return ' '
    case 'mark':
    case 'span':
    case 'time':
    case 'p':
      return inlineOf(node.children, page)
    default:
      throw noRule(node)
  }
}

function link(node, page) {
  // A button of the page has space around it, and no space in the HTML.
  const space = hasClass(node, 'press') ? ' ' : ''
  return `${space}[${inline(node, page)}](${page.addressOf(node.attributes.href)})${space}`
}

function codeText(text) {
  const marks = '`'.repeat(longestTicks(text) + 1)
  const space = /^`|`$/.test(text) ? ' ' : ''
  return `${marks}${space}${text}${space}${marks}`
}

function escaped(text) {
  return text.replace(/[\\`*[\]]|<(?=[a-z/!])|(?<![\p{L}\d])_|_(?![\p{L}\d])/giu, '\\$&')
}
