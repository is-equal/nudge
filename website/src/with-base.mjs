// A quoted value is one piece, so a ">" or an "href=" inside it changes nothing.
const skippedOrTag = /<!--[\s\S]*?-->|<(script|style)\b[\s\S]*?<\/\1>|<(?:a|img)\s(?:"[^"]*"|'[^']*'|[^"'>])*>/gi
const quotedAttribute = /([^\s"'=<>/]+)=(?:"([^"]*)"|'([^']*)')/g

/** Adds the folder of the website to each root link of a page: "/mcp/" becomes "/nudge/mcp/". */
export function withBase(html, base) {
  return html.replace(skippedOrTag, (tag) => (/^<(?:a|img)\s/i.test(tag) ? tagWithBase(tag, base) : tag))
}

function tagWithBase(tag, base) {
  return tag.replace(quotedAttribute, (attribute, name, double, single) => {
    const link = double ?? single
    if (!/^(?:href|src)$/i.test(name) || !needsBase(link, base)) return attribute
    return attribute.replace(link, () => base + link)
  })
}

function needsBase(link, base) {
  if (!/^\/(?!\/)/.test(link)) return false
  return link.split(/[/?#]/, 2)[1] !== base.slice(1)
}
