import assert from 'node:assert/strict'
import { test } from 'node:test'
import { askedPath, closestPage, localeOfPath, shortened } from '../src/missing-page.mjs'

const locales = ['root', 'pt-br', 'es']
const slugs = ['ai', 'learn/1', 'learn/2', 'reference', 'reference/run', 'reference/needs-parallel']

for (const [path, expected] of [
  ['lern/1', 'learn/1'],
  ['reference/needs-paralel', 'reference/needs-parallel'],
  ['Reference/Run', 'reference/run'],
  ['reference/run.html', 'reference/run'],
  ['es/lern/1', 'es/learn/1'],
  ['pt-br/referense', 'pt-br/reference'],
  ['pt-b/learn/1', 'pt-br/learn/1'],
]) {
  test(`"${path}" is close to "${expected}"`, () => assert.equal(closestPage(path, slugs, locales), expected))
}

for (const path of ['', 'x', 'as', 'es/xy', 'install', 'wp-login.php', 'reference/something-else', 'a'.repeat(5000)]) {
  test(`"${path.slice(0, 30)}" is close to no page`, () => assert.equal(closestPage(path, slugs, locales), undefined))
}

test('the language comes from the first folder of the address', () => {
  assert.deepEqual(['es/a', 'es', 'pt-br/a', 'essay', 'a/es'].map((path) => localeOfPath(path, locales)), ['es', 'es', 'pt-br', 'root', 'root'])
})

test('the address shows without the folder of the website and with its letters', () => {
  assert.equal(askedPath('/nudge/es/lecci%C3%B3n/', '/nudge'), 'es/lección')
})

test('an address with a bad escape stays as it is', () => {
  assert.equal(askedPath('/nudge/%zz', '/nudge'), '%zz')
})

test('an address loses the signs that do not show or that turn the text around', () => {
  assert.equal(askedPath('/nudge/a%00%0A%E2%80%AEb', '/nudge'), 'ab')
})

test('a long address is cut', () => {
  assert.equal(shortened('a'.repeat(500)), `${'a'.repeat(60)}…`)
})
