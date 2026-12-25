import starlight from '@astrojs/starlight'
import tailwindcss from '@tailwindcss/vite'
import { defineConfig, fontProviders, passthroughImageService } from 'astro/config'
import { base, locales, site } from './src/address.mjs'
import { markdownFiles } from './src/markdown/integration.mjs'
import { sidebar } from './src/sidebar.mjs'

// A link preview needs the whole address.
const preview = `${site}${base}/preview.png`

// The image shows only the logo, so its text is the same in the three languages.
const previewText = 'nudge'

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
        { tag: 'meta', attrs: { property: 'og:image:alt', content: previewText } },
        { tag: 'meta', attrs: { name: 'twitter:image', content: preview } },
        { tag: 'meta', attrs: { name: 'twitter:image:alt', content: previewText } },
        // For a browser that takes no SVG icon. With the size, the others choose the SVG.
        { tag: 'link', attrs: { rel: 'icon', href: `${base}/favicon.ico`, sizes: '32x32' } },
        // The home screen of an iPhone takes no SVG.
        { tag: 'link', attrs: { rel: 'apple-touch-icon', href: `${base}/apple-touch-icon.png` } },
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
