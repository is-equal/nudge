import assert from 'node:assert/strict'
import { test } from 'node:test'
import { withTableBoxes } from '../src/table-box.mjs'

test('each table of Markdown gets its own box', () => {
  const table = '<table><tbody>\n<tr><td>a</td></tr></tbody></table>'
  assert.equal(withTableBoxes(`${table}<p>b</p>${table}`), `<div class="table-box">${table}</div><p>b</p><div class="table-box">${table}</div>`)
})

test('a table of a component does not change', () => {
  const html = '<table role="table"><tbody></tbody></table>'
  assert.equal(withTableBoxes(html), html)
})
