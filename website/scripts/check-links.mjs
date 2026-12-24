import { existsSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { base, locales, site } from '../src/address.mjs'
import { sidebar } from '../src/sidebar.mjs'
import { checkWebsite } from './website-problems.mjs'
import { readTexts, textProblems } from './text-problems.mjs'

const dist = fileURLToPath(new URL('../dist/', import.meta.url))
const docs = fileURLToPath(new URL('../src/content/docs/', import.meta.url))

if (!existsSync(dist)) {
  console.error('check-links: website/dist does not exist. Run "npm run build" first.')
  process.exit(1)
}

const { pageCount, problems: websiteProblems } = checkWebsite({ dist, site, base, locales, sidebar })
const texts = readTexts(dist, docs)
const problems = [...websiteProblems, ...textProblems(texts, { site, base, locales })]
if (problems.length > 0) {
  console.error(`${problems.join('\n')}\n\ncheck-links: ${problems.length} problems in ${pageCount} pages`)
  process.exit(1)
}
console.log(`check-links: ${pageCount} pages, no broken link or file, same pages in each language, the menu and the sitemap`)
console.log(`check-links: ${texts.texts.size} text files for the AI models, with the code of the pages and no broken link`)
