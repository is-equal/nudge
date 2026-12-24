import starlight from '@astrojs/starlight'
import tailwindcss from '@tailwindcss/vite'
import { defineConfig, fontProviders, passthroughImageService } from 'astro/config'
import { base, locales, site } from './src/address.mjs'
import { markdownFiles } from './src/markdown/integration.mjs'
import { sidebar } from './src/sidebar.mjs'

// A link preview needs the whole address.
const preview = `${site}${base}/preview.png`

const letters = { provider: fontProviders.google(), subsets: ['latin', 'latin-ext'], styles: ['normal'] }

export default defineConfig({
  site,
  base,
  trailingSlash: 'always',
  fonts: [
    {
      ...letters,
      name: 'Inter',
      cssVariable: '--font-inter',
      weights: [400, 600, 800],
      fallbacks: ['Helvetica Neue', 'Arial', 'sans-serif'],
    },
    {
      ...letters,
      name: 'JetBrains Mono',
      cssVariable: '--font-jetbrains-mono',
      weights: [400, 600],
      fallbacks: ['ui-monospace', 'Menlo', 'Consolas', 'monospace'],
    },
  ],
  vite: { plugins: [tailwindcss()] },
  image: { service: passthroughImageService() },
  // Curly quotes and long dashes would change "--name" and quoted text in the prose.
  markdown: { smartypants: false },
  integrations: [
    starlight({
      title: 'nudge',
      defaultLocale: 'root',
      locales,
      sidebar,
      routeMiddleware: ['./src/plugins/page-head.ts', './src/plugins/section-menu.ts'],
      // src/pages/404.astro replaces it.
      disable404Route: true,
      customCss: ['./src/styles/index.css'],
      favicon: '/favicon.svg',
      head: [
        { tag: 'meta', attrs: { property: 'og:image', content: preview } },
        { tag: 'meta', attrs: { property: 'og:image:width', content: '1200' } },
        { tag: 'meta', attrs: { property: 'og:image:height', content: '630' } },
        { tag: 'meta', attrs: { property: 'og:image:alt', content: 'nudge: plain rules for coding agents' } },
        { tag: 'meta', attrs: { name: 'twitter:image', content: preview } },
      ],
      components: {
        Head: './src/components/overrides/Head.astro',
        ThemeProvider: './src/components/overrides/ThemeProvider.astro',
        ThemeSelect: './src/components/overrides/ThemeSelect.astro',
        PageFrame: './src/components/overrides/PageFrame.astro',
        Header: './src/components/overrides/Header.astro',
        Search: './src/components/overrides/Search.astro',
        Sidebar: './src/components/overrides/Sidebar.astro',
        Hero: './src/components/overrides/Hero.astro',
        Footer: './src/components/overrides/Footer.astro',
        PageTitle: './src/components/overrides/PageTitle.astro',
        PageSidebar: './src/components/overrides/PageSidebar.astro',
        TwoColumnContent: './src/components/overrides/TwoColumnContent.astro',
      },
    }),
    markdownFiles({ sidebar }),
  ],
})
