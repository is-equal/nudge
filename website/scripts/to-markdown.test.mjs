import assert from 'node:assert/strict'
import { test } from 'node:test'
import { markdownLink } from '../src/markdown/address.mjs'
import { toMarkdown } from '../src/markdown/to-markdown.mjs'

function markdownOf(body, lang = 'en') {
  const html = `<main lang="${lang}"><h1>Run</h1>${body}</main>`
  return toMarkdown(html, { path: 'a', addressOf: markdownLink, index: '/nudge/llms.txt' })
}

/** The text after the title and the notice, which every page has. */
function bodyOf(...parts) {
  return markdownOf(...parts).split('llms.txt](/nudge/llms.txt)\n')[1].trim()
}

const line = (code) => `<div class="ec-line"><div class="code">${code}</div></div>`
const block = (language, lines, classes = '') =>
  `<div class="expressive-code"><figure class="frame ${classes}"><figcaption>Terminal window</figcaption><pre data-language="${language}"><code>${lines.map(line).join('')}</code></pre><div class="copy"><button>Copy</button></div></figure></div>`

test('the file starts with the title and has the link to the index', () => {
  assert.equal(markdownOf(''), '# Run\n\n> All pages: [llms.txt](/nudge/llms.txt)\n')
})

test('a block of code keeps its language, its spaces, its tabs and its empty lines', () => {
  const html = block('make', ['<span>test:</span>', '\n', '<span>\t</span><span>npm &amp;&amp; &lt;a&gt;</span>'])
  assert.equal(bodyOf(html), '```make\ntest:\n\n\tnpm && <a>\n```')
})

test('a link to a page goes to its Markdown, and a link to another site stays', () => {
  const html = '<p><a href="/nudge/es/reference/if/#x">a</a> <a href="/nudge/es/">b</a> <a href="https://a.org/b/">c</a></p>'
  assert.equal(bodyOf(html), '[a](https://is-equal.github.io/nudge/es/reference/if/index.md#x) [b](https://is-equal.github.io/nudge/es/index.md) [c](https://a.org/b/)')
})

test('a | in a table does not break it', () => {
  const html = '<table><thead><tr><th>Tool</th><th>Use</th></tr></thead><tbody><tr><td>a</td><td>You write <code>a | b</code>.</td></tr></tbody></table>'
  assert.equal(bodyOf(html), '| Tool | Use |\n| --- | --- |\n| a | You write `a \\| b`. |')
})

test('a sign of Markdown in the text stays as text', () => {
  assert.equal(bodyOf('<p>a * b, [c] and &lt;name&gt;</p>'), 'a \\* b, \\[c\\] and \\<name>')
})

test('a tag without a rule stops the build and says where', () => {
  assert.throws(() => bodyOf('<new-part class="x">a</new-part>'), /^Error: a: Markdown version: no rule for <new-part class="x">.*to-markdown\.mjs/)
})
