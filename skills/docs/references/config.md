# The script config file

The scripts read an optional JSON file, `<docs folder>/.nudge-docs.json`. It holds the project's
exceptions and style values, so the scripts keep no project fact. Every key is optional; a
missing key takes the default below. Keep the file next to the docs, because it describes them,
and commit it.

```json
{
  "links": {
    "skip": [".cache/"],
    "placeholders": ["path/to/page.md"],
    "not_yet": ["docs/operations-log.md"],
    "ignored_names": ["readme.md", "agents.md"],
    "known": [
      {"files": "*migrations/V*.sql", "why": "migration comments, which never change after they ran"},
      {"files": "docs/database.md", "lines": "/migrations/V", "why": "the table that lists those comments"}
    ],
    "roots": ["docs"],
    "names": ["docs"],
    "section_words": ["section"]
  },
  "svg": {"max_width": 960, "font_family": "Inter", "background": "#FFFFFF", "accent": "#C2255C"},
  "count_words": {"source_sections": ["Sources", "References", "Further reading"]},
  "impact": {"generic_terms": ["myapp"], "rules_heading": "Critical rules"}
}
```

| Key | Meaning | Default |
|---|---|---|
| `links.skip` | path prefixes that the link check neither reads nor resolves | none |
| `links.placeholders` | example references, not links | none |
| `links.not_yet` | files that the docs name on purpose and that do not exist yet | none |
| `links.ignored_names` | file names (lower case) that the text names as a kind of file, not a link | none |
| `links.known` | broken references that are listed apart and do not fail: `files` is a glob of the files, `lines` an optional text that the line must contain, `why` the reason | none |
| `links.roots` | folders where a bare path like `area/page.md` is also looked up | the docs folder |
| `links.names` | folders whose files a bare file name like `page.md` can mean | the docs folder |
| `links.section_words` | words between a path and a quoted section name, in the docs' languages | `section` |
| `svg.max_width` | the largest `viewBox` width; `null` turns the check off | 960 |
| `svg.font_family` | a font that the root `font-family` must name; `null` turns the check off | not checked |
| `svg.background` | the color of the first rect, the background; `null` turns the check off | `#FFFFFF` |
| `svg.accent` | the highlight color of the impact copies | `#C2255C` |
| `count_words.source_sections` | the headings of the source sections, which are not prose | `Sources`, `References`, `Further reading` |
| `impact.generic_terms` | names that half of the docs use (the product name, a module), so they are no match | none |
| `impact.rules_heading` | the heading of the critical-rules section of a page | `Critical rules` |

Add a `known` entry only for a file that must not change. A broken link in any other file is a
defect to fix.
