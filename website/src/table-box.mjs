// A table of a component has attributes, and its own form on a phone.
const markdownTable = /<table>[\s\S]*?<\/table>/g

/** Puts each table of Markdown in a box that scrolls, so that a wide table does not make the page scroll. */
export function withTableBoxes(html) {
  return html.replace(markdownTable, '<div class="table-box">$&</div>')
}
