const nextTag = /<!--[\s\S]*?-->|<(\/?)([a-z][\w-]*)((?:"[^"]*"|'[^']*'|[^"'>])*?)(\/?)>/gi
const voidTags = new Set(['br', 'hr', 'img', 'input', 'link', 'meta', 'source', 'wbr'])
const rawTags = new Set(['script', 'style', 'textarea'])

/**
 * Reads the HTML that the build writes. A tag is { name, attributes, children }, and a text is a string.
 * It accepts only HTML that closes each tag, as Astro does.
 */
export function parseHtml(html) {
  const root = { name: 'root', attributes: {}, children: [] }
  const open = [root]
  let end = 0
  nextTag.lastIndex = 0
  for (let match; (match = nextTag.exec(html)); ) {
    const [tag, closes, rawName, attributeText, closesItself] = match
    addText(open.at(-1), html.slice(end, match.index))
    end = nextTag.lastIndex
    if (!rawName) continue
    const name = rawName.toLowerCase()
    if (closes) {
      const opened = open.pop()
      if (opened.name !== name) throw new Error(`${tag} closes <${opened.name}>`)
      continue
    }
    const node = { name, attributes: attributesOf(attributeText), children: [] }
    open.at(-1).children.push(node)
    if (rawTags.has(name)) {
      const close = html.indexOf(`</${name}>`, end)
      node.children.push(name === 'textarea' ? decode(html.slice(end, close)) : html.slice(end, close))
      nextTag.lastIndex = end = close + name.length + 3
    } else if (!closesItself && !voidTags.has(name)) open.push(node)
  }
  if (open.length > 1) throw new Error(`<${open.at(-1).name}> is not closed`)
  return root
}

function addText(parent, text) {
  if (text) parent.children.push(decode(text))
}

export function attributesOf(text) {
  const found = text.matchAll(/([^\s"'=<>/]+)(?:\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>]+)))?/g)
  return Object.fromEntries([...found].map(([, name, double, single, bare]) => [name.toLowerCase(), decode(double ?? single ?? bare ?? '')]))
}

export function decode(text) {
  const names = { amp: '&', quot: '"', apos: "'", lt: '<', gt: '>', nbsp: ' ' }
  return text.replace(/&(?:#(x?)([\da-f]+)|(amp|quot|apos|lt|gt|nbsp));/gi, (_, hex, digits, name) =>
    digits ? String.fromCodePoint(parseInt(digits, hex ? 16 : 10)) : names[name.toLowerCase()],
  )
}

export function hasClass(node, name) {
  return (node.attributes?.class ?? '').split(/\s+/).includes(name)
}

/** Every tag inside this one, in the order of the page. */
export function descendants(node) {
  return node.children.filter((child) => typeof child !== 'string').flatMap((child) => [child, ...descendants(child)])
}

export function textOf(node) {
  return typeof node === 'string' ? node : node.children.map(textOf).join('')
}
