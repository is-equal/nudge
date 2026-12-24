import assert from 'node:assert/strict'
import { test } from 'node:test'
import { withUnbrokenCode } from '../src/unbroken-code.mjs'

test('a short code stays on one line', () => {
  assert.equal(withUnbrokenCode('Use <code dir="auto">nudge sync</code>.'), 'Use <code class="whole" dir="auto">nudge sync</code>.')
})

test('a sign that HTML writes with many letters counts as one letter', () => {
  assert.equal(withUnbrokenCode('<code>a &amp;&amp; b &gt; c</code>'), '<code class="whole">a &amp;&amp; b &gt; c</code>')
})

test('a word with a hyphen stays whole in a short code', () => {
  assert.equal(withUnbrokenCode('<code>nudge --check</code>'), '<code class="whole">nudge <span class="unbroken-word">--check</span></code>')
})

test('a word with a hyphen stays whole in a long code', () => {
  assert.equal(
    withUnbrokenCode('<code>nudge publish --confirm=publish now</code>'),
    '<code>nudge publish <span class="unbroken-word">--confirm=publish</span> now</code>',
  )
})

test('a block of code and a script do not change', () => {
  const html = '<pre><code>a-b</code></pre><script>x = "<code>a-b</code>"</script>'
  assert.equal(withUnbrokenCode(html), html)
})
