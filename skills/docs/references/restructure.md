# Restructure a page

Use this for a split into a main page and a reference page, a merge, a move to the page
standard, a move of a section to another page, or a rename of rule IDs. Read the parts of the
project's docs conventions about the page skeleton, reference pages and rule IDs first. Below,
`$S` stands for `python3 <this skill's folder>/scripts`.

## Lose no rule

1. Save the original before the first edit: `git show HEAD:<page> > <scratch>/orig.md`, or copy
   the working file if it has uncommitted changes that you keep.
2. Move whole sections with their heading text, so an anchor only changes file.
3. Run `$S/check_split.py <scratch>/orig.md <page> <reference page>`. Every missing item is
   either a line that you changed on purpose (say which and why) or a defect to fix.
4. Count the main page before and after with `$S/count_words.py`, and report both numbers.

## Keep every reference working

1. List the anchors and the section names that moved.
2. Search the whole repository, not only the docs folder, because code comments cite sections
   by link and by quoted name:

   ```sh
   git grep -n "<page>.md#"
   git grep -n '<page>.md.*section "'
   ```

3. For each hit, either point it at the new file or keep a short section with the same heading
   in the main page. Prefer the short section when a central section is cited from many places
   or from a file that must not change.
4. Never edit a file that the project says must not change (for example an applied database
   migration). Its broken references belong in the `known` list of the config file
   ([config.md](config.md)), with the reason.
5. If you edit a code comment, run the checks of that part of the project before the commit.
6. Run `$S/check_links.py` until it reports 0 broken.

## Rename rule IDs

1. Pick a prefix that no other page uses; search for it first (`git grep -nwE "<PREFIX>[0-9]+"`).
2. Rename every use inside the page, but check each hit: a page can also cite an ID of another
   page with the same letters.
3. Search the other docs, code comments and test names for the old IDs next to a link to the
   page, and rename those too. An old ID without a link on the same line needs a look at its
   context.
