// The pages name the parts of the kit. These tests fail when the kit changes and the pages do not.
import assert from 'node:assert/strict'
import { readdirSync, readFileSync } from 'node:fs'
import { test } from 'node:test'

const repository = new URL('../../', import.meta.url)
const read = (path) => readFileSync(new URL(path, repository), 'utf8')
const page = (locale, name) => read(`website/src/content/docs/${locale}${name}.mdx`)
const locales = ['', 'pt-br/', 'es/']
const unique = (text, pattern) => [...new Set(text.match(pattern))].sort()

/** The rows of the first table of tools of a doc in docs/mcp/. */
const toolsOf = (server, name) => unique(read(`docs/mcp/${server}.md`).match(/## Tools\n[^]*?\n## /)[0], new RegExp(`(?<=\`)${name}_[a-z_]+(?=\`)`, 'g'))
const filesystemTools = toolsOf('filesystem-mcp', 'filesystem')
const gitTools = toolsOf('git-mcp', 'git')

for (const locale of locales) {
  test(`${locale || 'en/'}: the page of files lists every tool of filesystem-mcp`, () => {
    assert.deepEqual(unique(page(locale, 'mcp/filesystem'), /filesystem_[a-z_]+/g), filesystemTools)
  })

  test(`${locale || 'en/'}: the page of git names only tools that exist, and the right numbers`, () => {
    const text = page(locale, 'mcp/git')
    for (const tool of unique(text, /git_[a-z_]+/g)) assert.ok(gitTools.includes(tool), tool)
    const [, all, read, write] = text.match(/(\d+): (\d+) \D+ (\d+)/).map(Number)
    assert.deepEqual([all, read + write], [gitTools.length, gitTools.length])
  })

  test(`${locale || 'en/'}: the page of the servers has the number of tools of each one`, () => {
    const numbers = page(locale, 'mcp/index').match(/(?<=\/\) \| )\d+/g).map(Number)
    assert.deepEqual(numbers, [filesystemTools.length, gitTools.length])
  })

  test(`${locale || 'en/'}: the page of the rules lists every rule of the kit`, () => {
    const rules = readdirSync(new URL('templates/rules/', repository)).sort()
    assert.deepEqual(unique(page(locale, 'guide/rules'), /(?<=templates\/rules\/)[a-z-]+\.md/g), rules)
  })

  test(`${locale || 'en/'}: the page of the skills has a title for each skill`, () => {
    const skills = readdirSync(new URL('skills/', repository), { withFileTypes: true }).filter((entry) => entry.isDirectory())
    assert.deepEqual(unique(page(locale, 'guide/skills'), /(?<=^## )\w+$/gm), skills.map(({ name }) => name).sort())
  })

  test(`${locale || 'en/'}: the home, the start page and the page of the skills list every agent`, () => {
    const agents = readdirSync(new URL('agents/', repository)).map((file) => file.replace(/\.md$/, '')).sort()
    const [, section] = page(locale, 'guide/skills').split(/^## \w+ \w+$/m)
    assert.deepEqual(unique(section, /(?<=^\| `)[a-z-]+/gm), agents)
    assert.deepEqual(unique(page(locale, 'index').match(/<dl>[^]*?<\/dl>/)[0], /(?<=<dt>)[^<]+/g), agents)
    const [, row] = page(locale, 'guide/start').match(/^\| \[[^\]]+\]\([^)]*skills\/#[^)]*\): ([^|]+)/m)
    assert.deepEqual(unique(row, /(?<=`)[a-z-]+(?=`)/g), agents)
  })
}
