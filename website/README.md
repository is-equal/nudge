# Website of nudge

The website of nudge, made with Astro and Starlight, at <https://is-equal.github.io/nudge/>.

## Run

In the folder `website/`:

```sh
nvm use
npm ci --ignore-scripts
npm run dev
```

Open <http://localhost:4321/nudge/>. The search works only on the built website: run
`npm run build` and then `npm run preview`.

| Command | What it does |
|---|---|
| `npm run dev` | opens the website for writing |
| `npm run build` | builds the website in `dist/` |
| `npm run preview` | opens the built website, with the search |
| `npm test` | tests the scripts, and compares the pages with the kit |
| `npm run check` | runs the tests, builds the website and checks the links, the three languages and the text versions |

The first `build` needs the internet, because it downloads the fonts from Google.

The `overrides` in `package.json` give `svgo` the corrected versions of `css-select`, `css-what` and
`domutils`, because `svgo` 4.1.0 asks for versions with known vulnerabilities. Remove them when
`svgo` asks for the corrected ones.

An agent tool that starts in this folder finds the docs of Astro as an MCP server, in `.mcp.json`.
The file is not at the root of the repository, because the root is the `nudge` plugin, and the
plugin would give that server to each person who installs it.

## Where each thing is

| Folder or file | What it has |
|---|---|
| `src/content/docs/` | the pages in English, the default language; `pt-br/` and `es/` have the translations |
| `DESIGN.md` | the message, the look and the logo, for a person or an agent that changes a page |
| `src/sidebar.mjs` | the order of the pages in the menu. Each group is a link of the top bar |
| `src/address.mjs` | the public address of the website |
| `src/components/home/Drift.astro` | the picture at the top of the home |
| `src/components/overrides/` | the parts of Starlight that the website changes |
| `src/styles/tokens.css` | the design system: colors, font sizes, lines, shadows and times |
| `src/styles/content.css` | the look of what comes from Markdown and from Starlight |
| `src/markdown/` | the text versions for AI models: `llms.txt`, `llms-full.txt` and the `index.md` of each page |
| `scripts/` | the checks |
| `src/assets/logo.svg` | the logo, inline in the top bar, so its word follows the theme |
| `public/favicon.svg`, `favicon.ico`, `apple-touch-icon.png` | the icon, its copy for a browser without SVG icons, and the one of an iPhone |
| `public/preview.png` | the image of a shared link |

## Write a page

1. Create the `.mdx` file with the same English name in the three folders: the main one, `pt-br/`
   and `es/`. Write `title` and `description` at the start.
2. Put the page in `src/sidebar.mjs`.
3. Run `npm run check`.

The three pages say the same thing. The code and the terminal output are the same in the three, in
English. A link of a translated page starts with `/pt-br/` or `/es/`. The Spanish is that of Latin
America.

Run each command before you show it, and copy its real output. You can remove lines from a long
output. Put the limit of a feature next to the feature.

Use a `terminal` block for a command with its output. Its button copies only the lines that start
with `$ `.

A new component also goes to the text versions for AI, from its HTML. A tag without a rule stops the
build with its name: say in `src/markdown/to-markdown.mjs` what it becomes.

Each page opens in the language of its address. Only the English home sends a visitor to another
language, the one that they chose before (`src/components/HomeLanguage.astro`). For a visitor who did
not choose, it offers the language of the browser (`src/components/LanguageOffer.astro`), because
nobody has to leave a page without asking.

## Change the look

1. In a component, use the Tailwind classes with the names of `tokens.css`: `bg-yellow`, `p-4`,
   `text-note`. If a color or a size is missing, create its name there.
2. Use `content.css` only for what does not accept a class.
3. Each color has one job: yellow is nudge and what is chosen, orange is the one thing to press,
   green is "same as the kit" and red is "out of its place".
4. A motion plays once, has a button to play it again, and does not change the height of the page.
   The HTML has its end, for a reader without JavaScript or with reduced motion.

## Commits and publication

Use `docs:`, `build:` or `ci:` for a commit that changes only the website, because `feat:`, `fix:`
and `perf:` release a new version of the kit.

`.github/workflows/website.yml` checks each pull request and puts `main` on GitHub Pages. The
repository must have "GitHub Actions" as the source, in Settings, Pages.
