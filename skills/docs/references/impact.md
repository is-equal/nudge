# Impact mode

Goal: show which docs and diagrams a change touches, before or after the code changes. Write
everything to a scratch folder outside the repository, unless the person asks for files in it.
Below, `$S` stands for `python3 <this skill's folder>/scripts`.

1. Run the script with what you have:

   ```sh
   $S/impact.py --out <scratch>/impact --diff main..HEAD
   $S/impact.py --out <scratch>/impact --diff worktree
   $S/impact.py --out <scratch>/impact --terms SyncEngine "push limit"
   ```

   For a description without code, give `--terms` with the code names and the diagram labels of
   the parts that the change touches; read the area's top page to find them.
2. The script writes `impact.md` and highlighted copies of the touched SVGs (`.svg` and `.png`)
   in the accent color of the config file. Matches are by name, so check them: open each PNG,
   drop a false match, and add a box or an arrow that the change touches but the script missed
   (copy the highlight snippet from [svg-snippets.md](svg-snippets.md) into the copy, never into
   the docs).
3. Read the critical rules and the flow sections of each touched page. List the rules that the
   change can break.
4. Fill the table at the end of `impact.md`, in the language of the docs, one row per part:

   | Part | What changes | Rules at risk | Pages to update |
   |---|---|---|---|
   | `SyncEngine` | the push sends batches of 50 | SY3, SY7 | `sync.md`, `android/sync.md` |

5. Give the person the path of `impact.md` and of the highlighted PNGs. If the person wants a
   view to review, build it in the tool's medium from these files
   ([proposals.md](proposals.md)); it is a temporary view, never the source.
