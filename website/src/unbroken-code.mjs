const longestWholeCode = 20

// The blocks of code have their own rule, in src/plugins/unbroken-words.mjs.
const skippedOrCode = /<!--[\s\S]*?-->|<(script|style|pre|textarea)\b[\s\S]*?<\/\1>|<code( dir="auto")?>([^<]*)<\/code>/gi

/**
 * Keeps the code of a sentence in one piece, because a browser breaks a line after a hyphen. A short code
 * stays on one line, except in a wide table on a phone. In every code, each word with a hyphen stays whole.
 * content.css has the looks.
 */
export function withUnbrokenCode(html) {
  return html.replace(skippedOrCode, (match, _, direction = '', code) => {
    if (code === undefined) return match
    const whole = lengthOf(code) <= longestWholeCode ? ' class="whole"' : ''
    return `<code${whole}${direction}>${code.replace(/\S*-\S*/g, '<span class="unbroken-word">$&</span>')}</code>`
  })
}

function lengthOf(html) {
  return html.replace(/&[#\w]+;/g, '.').length
}
