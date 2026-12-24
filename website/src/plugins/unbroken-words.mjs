import { ExpressiveCodeAnnotation } from '@astrojs/starlight/expressive-code'

/**
 * Breaks a long line at a space, because the browser can also break it after a hyphen, for example in
 * "--tags". The "{" at the end of a line stays with the word before it, because alone in the next row
 * it looks like a line of its own. So does the number at the end of "failed with exit code 1".
 * A word that is wider than the block still breaks, so nothing is cut.
 */
export function unbrokenWords() {
  return {
    name: 'unbroken-words',
    baseStyles: `
      .unbroken-word { display: inline-block; max-width: 100%; text-indent: 0; }
      pre.wrap .ec-line .code { min-width: 0; overflow-wrap: anywhere; }
    `,
    hooks: {
      postprocessAnalyzedCode: ({ codeBlock }) => {
        for (const line of codeBlock.getLines()) {
          for (const match of line.text.matchAll(/\S+ (?:\{|\d+)$|\S*-\S*/g)) {
            const inlineRange = { columnStart: match.index, columnEnd: match.index + match[0].length }
            line.addAnnotation(new UnbrokenWord({ inlineRange, renderPhase: 'latest' }))
          }
        }
      },
    },
  }
}

class UnbrokenWord extends ExpressiveCodeAnnotation {
  render({ nodesToTransform }) {
    return nodesToTransform.map((node) => ({
      type: 'element',
      tagName: 'span',
      properties: { className: ['unbroken-word'] },
      // A word with many colors comes in a root node, which Astro refuses inside an element.
      children: node.type === 'root' ? node.children : [node],
    }))
  }
}
