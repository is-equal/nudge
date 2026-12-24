// The order of the menu. The text of a link is the title of its page, and each group is a link of the top bar.
const group = (label, pt, es, items) => ({ label, translations: { 'pt-BR': pt, es }, items })

export const sidebar = [
  group('Guide', 'Guia', 'Guía', ['guide/start', 'guide/skills', 'guide/rules', 'guide/tools', 'guide/limits']),
  group('MCP servers', 'Servidores MCP', 'Servidores MCP', ['mcp', 'mcp/filesystem', 'mcp/git', 'mcp/secret-files']),
]
