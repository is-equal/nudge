# Impact of a change

Goal: show which docs and diagrams a change touches, before or after the code changes. Write
everything to a scratch folder outside the repository, unless the person asks for files in it.

1. List the parts that the change touches: the changed files (`git diff --name-only <range>` or
   the uncommitted changes), or, for a change that is only a description, the code names and
   the diagram labels of its parts. Read the area's top page to find them.
2. Search the docs, the SVG text and the code comments for each name: the class, the file, the
   package folder and the labels that the diagrams use. A name that half of the docs use (the
   product, a common folder) is no evidence; drop it.
3. Read each page that a search found, and drop the false matches. Read its critical rules and
   its flow sections, and list the rules that the change can break.
4. For each touched diagram, copy it to the scratch folder, add the highlight snippet of
   [svg-snippets.md](svg-snippets.md) around each touched box or arrow (in the copy, never in
   the docs), and render it with `nudge explain check-svg --png <scratch> <copy>`.
5. Write `impact.md` in the scratch folder, in the language of the docs, one row per part:

   | Part | What changes | Rules at risk | Pages to update |
   |---|---|---|---|
   | `SyncEngine` | the push sends batches of 50 | SY3, SY7 | `sync.md`, `android/sync.md` |

6. Give the person the path of `impact.md` and of the highlighted PNGs. If the person wants a
   view to review, build it in the tool's medium from these files
   ([proposals.md](proposals.md)); it is a temporary view, never the source.
