/** Text of the frontmatter to HTML: `word` becomes code. */
export function withCode(text: string) {
  const safe = text.replaceAll('&', '&amp;').replaceAll('<', '&lt;')
  return safe.replace(/`([^`]+)`/g, '<code>$1</code>')
}
