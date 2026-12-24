import { defineEcConfig } from '@astrojs/starlight/expressive-code'
import terminal from './src/plugins/terminal.tmLanguage.json' with { type: 'json' }
import { terminalCopy } from './src/plugins/terminal-copy.mjs'
import { unbrokenWords } from './src/plugins/unbroken-words.mjs'

function customizeTheme(theme) {
  withoutItalics(theme)
  theme.settings.push(
    // The theme gives no color to an error, and its red is close to the color of a value.
    { scope: ['invalid'], settings: { foreground: theme.colors['terminal.ansiRed'], fontStyle: 'underline' } },
  )
}

// The website does not load the italic of the code font, and a slanted copy looks broken.
function withoutItalics(theme) {
  for (const { settings } of theme.settings) {
    if (settings.fontStyle?.includes('italic')) settings.fontStyle = ''
  }
}

const plain = { frame: 'none' }

export default defineEcConfig({
  themes: ['catppuccin-macchiato', 'catppuccin-latte'],
  customizeTheme,
  // WCAG asks for 4.5. Thin colored letters read badly there, and the pages of the website differ a little from the background of the theme.
  minSyntaxHighlightingColorContrast: 5.5,
  // Keeps the tabs, because a Makefile with spaces in their place does not run. content.css gives them their width.
  tabWidth: 0,
  shiki: { langs: [terminal] },
  plugins: [unbrokenWords(), terminalCopy()],
  defaultProps: {
    wrap: true,
    hangingIndent: 2,
    overridesByLang: { bash: plain, json: plain, markdown: plain, powershell: plain, text: plain, yaml: plain, terminal: { frame: 'terminal' } },
  },
  styleOverrides: {
    borderRadius: 'var(--nudge-radius)',
    borderWidth: 'var(--nudge-border)',
    borderColor: 'var(--nudge-line)',
    codeFontFamily: 'var(--sl-font-mono)',
    codeFontSize: '0.9375rem',
    codeLineHeight: '1.65',
    frames: { shadowColor: 'transparent' },
  },
})
