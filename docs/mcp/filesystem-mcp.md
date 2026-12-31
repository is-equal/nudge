# filesystem-mcp

filesystem-mcp gives an AI agent file tools inside the folders you allow. It speaks MCP on stdio.
The envelope, the error codes, the shared flags and the audit log are in [contract.md](contract.md).

```sh
filesystem-mcp --root /path/to/project
```

The `nudge-filesystem` plugin of the kit starts it for Claude Code, Codex and Antigravity
(`plugins/nudge-filesystem/`): it runs the installed `filesystem-mcp` from `PATH` with `--expect-version`, the
lowest server version that the plugin needs, and an older server warns once
([contract.md](contract.md#the-version-the-plugin-expects)). Without `--root` the server takes the project folder from the client ([contract.md](contract.md#the-project-folder-from-the-client)).

## Tools

| Tool | Effect | What it does |
|---|---|---|
| `filesystem_read_files` | read | Reads one or more text files, whole or by line range, with the sha256 of each. |
| `filesystem_list_directory` | read | Lists a directory, sorted, down to a depth. |
| `filesystem_get_metadata` | read | Says whether paths exist, with their type, size, mode, time and, on request, sha256. |
| `filesystem_search` | read | Finds files by name, or lines by literal text or RE2 regex. |
| `filesystem_diff` | read | Compares two files or two directories. |
| `filesystem_preview_changes` | read | Shows what a list of changes would do and returns a `state_token`. |
| `filesystem_list_backups` | read | Lists the saved backups, newest first. |
| `filesystem_apply_changes` | destructive | Writes, edits, appends, patches, creates directories, moves, copies and deletes. |
| `filesystem_replace` | destructive | Replaces a text, or what a regex matches, in many files, after a preview. |
| `filesystem_restore_backup` | destructive | Puts files back as a backup saved them. |

With `--profile read` the server offers only the seven read tools.

## Reading and searching

An agent can read and search text with these tools alone.

`filesystem_search` (`mode` is `name`, `text` or `regex`; regex is Go RE2):

| Param | Meaning |
|---|---|
| `output_mode` | `files` (default) returns `files`, the paths. `count` returns `counts` (`path`, `count`) and a `total` for the files listed; the count is of matching lines, or of matches with `multiline`. `content` returns `matches`: `path`, `line` and `text`, cut to `line_length`. A `name` search always returns `files`. |
| `context` | 0 to 10 lines around each match, in `content` mode only. Overlapping and touching ranges merge, up to 60 lines in a block, so every page makes progress; a block longer than the response budget is cut with a warning. Each result is then a block: `line` and `end_line` bound it, `text` holds its lines and `matches` lists the line numbers that matched. `max_results` and the cursor count blocks. Not with `multiline`. |
| `multiline` | The regex runs over the whole file, so `\n` and `(?s)` work (add `(?m)` for `^` and `$` per line). A `text` query then may hold newlines. Each match has `line`, `end_line` and its `text` cut to 500 characters. CRLF line ends count as `\n`, and the `\r` is dropped from the text. |
| `glob` | Filter on the path from the root, with `/` separators: `**` for any number of folders, `{a,b}` for either, other segments as in `path.Match`. A glob without `/` matches the file name at any depth; a leading `/` or `./` anchors it at the root. Each `{a,b}` alternative follows this rule on its own, so `{docs/a.md,AGENTS.md}` also finds an `AGENTS.md` in a subfolder, and `{docs/a.md,./AGENTS.md}` does not. It works with `extensions`; both must match. |
| `sort` | `path` (default) or `modified`, newest first. Each result in `counts` and `matches` then has `modified` (RFC 3339). `files` stays a list of strings; a parallel `modified` list has the time of each, in the same order. The default output has no time. |
| `line_length` | The most characters of a line that `content` returns, 20 to 4096, 200 by default. A longer line is cut around its first match, a quarter of the room before it, and `…` marks a start that was cut. Raise it for a file with long lines, such as a doc with one paragraph per line. |
| `include_ignored` | Also search what `.gitignore` ignores. |

`filesystem_list_directory` takes `glob`, `sort` (entries then carry `modified`) and
`include_ignored` the same way. With `glob` and `depth` it finds files by path.
`filesystem_read_files` takes `line_numbers`: each line starts with its number and a tab, and
`max_bytes_per_file` and the response budget count that prefix.

**A part of a Markdown file.** An item of `filesystem_read_files` takes `heading` or `item` in
place of a line range, because a guessed range can end before the section does:

- `heading` returns the whole section, from the heading to the line before the next heading of
  the same or a higher level. It is the title, or a part that only one title has, with or without
  the `#` marks. Several matches fail with `INVALID_ARGUMENT` and their lines; no match fails with
  `RESOURCE_NOT_FOUND` and some titles of the file.
- `item` returns the whole numbered list item with that number, with its paragraphs and sublists,
  up to the next item of its list. With `heading`, it is the item of that section.
- The result has `start_line`, `end_line` and the `heading` found. A heading or a number inside a
  fenced code block does not count, and a nested numbered item is not found.

**Large reads.** The files of one `filesystem_read_files` call share the response: about 90% of
`--max-response-bytes` is for them. What does not fit is never lost in silence:

- An item cut after a whole line has `truncated` and `next_line`, the `start_line` of the next read.
  An item cut inside a line that is too long has no `next_line`.
- After the first item that finds no room, the rest are not read. `files` lists each one with an
  error and, for a file inside the roots, its `size_bytes`; the size never asks the person anything.
- `next_batch` holds the unread items that fit together in the next call, ready to pass as `items`. It
  leaves out a path that is missing, secret or outside the roots.
- The call has one `LIMIT_EXCEEDED` error for all the unread items. With very many items, the
  list itself can be cut, and a warning says how many are not in it.

**Ignored files.** When git is on `PATH` and the root is in a work tree, a search and a listing run
`git ls-files -z --others --ignored --exclude-standard --directory` once and skip what it lists. That
is git's own answer: nested `.gitignore`, `.git/info/exclude`, `core.excludesFile` and negation, and
a tracked file is never ignored. `exclude_dirs` still applies (default `node_modules`). The
root and a folder named by `path` are searched even when git ignores them. A folder that holds its
own repository (an embedded one or a submodule) gets its own run, in that folder, at most 16 times
a call; past that, or when git fails there, a warning names the folders. The response says `"ignore":"git"` when the
rules applied and `"ignore":"default"` when git was not used (no git, no work tree, a failure), and
then only `.git` and the excluded folders are skipped. With `include_ignored` it says nothing. A
warning says so when git failed (other than "not a work tree") or printed more than 16 MiB, and then
its rules were not used.

Order is deterministic: the files are listed first, read by a pool of about `GOMAXPROCS` workers,
and the results are taken in list order, so the output and the cursor do not depend on the timing.
Each file is read once and matched as a whole; the query's literal (a `text` query, or the literal
prefix of a regex) is looked up with `bytes.Index` first, so a file without it costs no regex.

## Changing files

1. Read the file with `filesystem_read_files` and keep its `sha256`.
2. For an edit, a patch, a move or a delete, call `filesystem_preview_changes` with the changes.
   It returns the effect of each change, the hashes before and after, the conflicts, the risks and
   a `state_token`.
3. Call `filesystem_apply_changes` with the same changes, `expected_sha256` on each changed file,
   and the `state_token`. If the files changed since the preview, the call fails with
   `CONCURRENT_MODIFICATION` before it writes anything, and so does a file whose hash differs
   from its `expected_sha256`.

A `write` onto a file that exists needs `expected_sha256`, so the agent cannot replace content it
never read. Without it the call fails with `INVALID_ARGUMENT`, and the message says to read the file
first or to set `must_not_exist`. A `write` that creates a new file needs no hash. `edit` and
`patch` keep the hash optional, because their old text proves what the agent saw, and so does
`append`, which replaces nothing. Without the hash, they still work after another writer changed
another part of the file. An `old_text` that is not in the file fails with `CONTENT_MISMATCH`.

A change that is already in the file is `unchanged`, with a `note`, and not an error:

- A `write` whose content equals the file. The end state is what was asked.
- An `edit`, an `append` or a `patch` that this server applied before, when the same change arrives
  again and the file still has exactly the hash that its call left. After each successful apply the server
  records, in the project state, the key of the change (the file, the `expected_sha256` given and
  the change itself) and the hash of the file at the end of the call. The records are pruned with the backups, by
  `--backup-max-age` (24 hours by default) and a count. The server never guesses from the text, so a change of another
  writer is never taken for the agent's own: that edit fails.

A retry after a lost response is so safe, also for a call with several changes of one file. To append
the same text twice on purpose, pass the current sha256 of the file with the second one.

Each change is an object with `op` and `path`:

| `op` | Fields |
|---|---|
| `write` | `content`, `must_not_exist`, `expected_sha256` |
| `edit` | `edits` (each `old_text`, `new_text`, `replace_all`), `expected_sha256`. Without `replace_all`, `old_text` must occur exactly once. |
| `append` | `content`, `expected_sha256`. The file must exist. The text goes at the end, on a line of its own: a file that does not end with a line end gets one first, and a CRLF file gets CRLF. To put text in the middle, use `edit` with the line before it as `old_text`. |
| `patch` | A unified diff for one file, `expected_sha256` |
| `mkdir` | None |
| `move` | `to`, `overwrite` |
| `copy` | `to`, `overwrite`, `recursive` |
| `delete` | `recursive` |

`mode` is `all_or_nothing` by default: a failed change rolls back the earlier ones. With
`independent`, every change runs and has its own result.

Before the first change, `filesystem_apply_changes` saves a backup of every path it may touch and
returns `backup_id`. `filesystem_restore_backup` with that id undoes the call. The backups live in
the state folder, which is outside every root.

### The same change in many files

`filesystem_replace` replaces `old_text` with `new_text` in every file of `paths` (files or folders,
the root by default), filtered by `glob`, `extensions`, `exclude_dirs` and `include_ignored` as a
search. A file named in `paths` needs no filter to match.

1. Without `state_token` it changes nothing. It returns the exact totals (`files_matched`, `matches`),
   the matches of each file, up to three changed places per file with the lines `before` and `after`,
   as far as the response has room, and a `state_token`.
2. The same arguments with that `state_token` apply it, all files or none, with a backup.

The token covers the arguments and each file that matches with its content. If a file that matches
changed, or another file now matches, the call fails with `CONCURRENT_MODIFICATION` and changes
nothing. A retry of a call that was applied answers `already_applied` with its `backup_id`.

- `whole_word` skips a match inside a longer word. Letters of every language, digits and `_` make
  words.
- `regex` is Go RE2 over the whole file, with `^` and `$` at each line. In `new_text`, `${1}` and
  `${name}` are groups and `$$` is a dollar sign. A group that the expression does not have is
  refused, because Go would replace `$1x` with nothing.
- A file with only CRLF line ends is matched as if it had LF, and keeps CRLF.
- Secret, binary, too large and unreadable files are never changed, and a warning counts them.
- At most 1000 files and 50 MiB in one call, the limits of a backup, and 100,000 matches in a file.

**Retention.** A backup is removed when any one of these holds:

- it is older than `--backup-max-age` (24 hours by default);
- it is beyond the `--backup-keep` newest backups of the project (20 by default);
- the backups of the project total more than `--backup-max-bytes` (100 MiB by default); the oldest
  go first until the total is under the cap.

The backup of the call in progress is never removed, even when it alone is over the size cap. The
rules run when a backup is saved, and when a server starts. The records that make a repeated edit
or patch `unchanged` follow the same age rule.

A call whose `all_or_nothing` rollback succeeded left the project as it was, so it removes its own
backup at once and returns no `backup_id`. Every other call keeps its backup, even when all its
changes failed, because a failed change (a recursive delete, a copy) can have changed part of the
project before it failed. Retention cleans those up. A failed rollback keeps the backup too.

A rollback and a restore write only what differs from the backup in kind, content or permission bits. A
file that is still as it was saved needs no write, so a change that failed for lack of write permission
does not make the rollback fail. A folder that they make again gets its permission bits back, and an entry
that cannot be removed or put back is reported as a failure.

Backups are short-lived on purpose. Git covers the older history. The backup covers what git does
not: untracked and ignored files, and the states between two commits, for a day. There is no tool
to make a backup by hand; every apply makes its own.

### Several projects and several processes

The state is per project. The server keeps it in `<state-dir>/<hash>/`, where the hash comes from
the sorted real paths of the roots. Two projects never share backups, `filesystem_list_backups`
lists only the backups of its own project, and the pruning of one project never touches another.
Two servers on the same roots and the same `--state-dir` share the state.

`filesystem_apply_changes`, an apply of `filesystem_replace` and `filesystem_restore_backup` hold OS locks
for the whole call: the check of the hashes, the backup, the writes and the pruning. The locks are
hierarchical reader-writer locks on folders, so they depend on the paths only, never on `--state-dir`
or on the roots, and two servers with nested roots exclude each other:

- Exclusive on the folder that holds a changed entry, and on the entry itself when it is a folder
  that a move, a copy over it, a delete or a restore changes. For a new path, the nearest existing
  folder.
- Shared on every folder above, up to the filesystem root (those above the root of the server are
  taken when they can be opened). A writer inside `D/sub` so holds a shared lock on `D`, and a move
  or a recursive delete of `D`, which needs `D` exclusively, waits for it.

The requests of one call are merged per folder, with the strongest mode, and taken in the order of
the folders' device and inode, which does not depend on names or case, so two calls never deadlock.
Folders inside a root are opened through the same `os.Root` handle that the writes use, so the
locked folder is the one written to. Before and after the locks, a call checks that the path of the
root still leads to the folder the server opened at start; if the root was moved or replaced, the
call fails with `INVALID_STATE` and the message says to restart the server. After the locks are held,
the folders are worked out again and compared by identity without opening anything; if a folder
vanished or was replaced, the call starts again. A call costs one descriptor per folder. Past 512
folders it locks the deepest folder that holds all the paths, exclusively; if the process still runs
out of descriptors the call fails with `LIMIT_EXCEEDED`. Folders open with `O_NONBLOCK`, so a FIFO put
in place of a folder cannot hang the lock. A folder that cannot be opened for reading is replaced by
its nearest readable ancestor, locked exclusively.

Every call first takes a short turnstile lock in the state directory while it takes its folder
locks, so writers that overlap on a shared ancestor cannot keep a move of that ancestor waiting for
ever: new writers queue behind the move. It orders the calls that share a state directory; tools
with different state directories are not ordered, and a mover there can wait longer.

On Unix the lock is `flock` on the folder itself. On Windows it is `LockFileEx` on a file under
`%LOCALAPPDATA%\nudge\locks`, named by the volume serial number and the 128-bit file ID of the folder
(`GetFileInformationByHandleEx` with `FileIdInfo`), so it follows the folder when it is renamed and is
the same for every tool whatever its TMP. At start the server removes lock files unused for a day
that nobody holds. The Windows lock is untested: it was written and compiled, never run. A second
lock in the state directory guards the backups. A folder is locked as a unit, so a writer in a folder `D/sub/x` is not stopped by a writer
in `D/other`. A write into a folder without the read bit fails with `PERMISSION_DENIED`, because
`os.Root` opens each folder of a path for reading. So two server
processes that write the same file with the same `expected_sha256` cannot both succeed: the second
fails with `CONCURRENT_MODIFICATION` (or reports `unchanged` when the first wrote the very same content).
The lock lives for one call only, never across calls, and the OS frees it when a process dies. A call
that waits for the lock ends with the time limit of the call as `OPERATION_TIMEOUT`, and nothing is
changed. Reads take no lock.

## Flags

The shared flags are in [contract.md](contract.md). filesystem-mcp adds:

| Flag | Default | Meaning |
|---|---|---|
| `--max-file-bytes` | 2 MiB | Largest file the tools read whole or write. |
| `--max-batch` | 100 | Most items in one call. |
| `--max-results` | 1000 | Most search results in one call. |
| `--backup-keep` | 20 | Number of newest backups to keep for each project. |
| `--backup-max-age` | `24h` | A backup older than this is removed, and so is an applied record. |
| `--backup-max-bytes` | 100 MiB | The oldest backups are removed while the project's backups total more than this. |
| `--temp` | `true` | The tools also reach the system temp folders (`$TMPDIR`, and `/tmp` on Unix) by absolute path, with the same previews, `expected_sha256` and backups. A relative path always means the project. A temp folder that holds the project or the state dir stays closed. `--temp=false` keeps the tools in the roots. |

Three actions need `--allow-destructive`: deleting a directory with its content, replacing a
non-empty directory, and a restore that would delete a directory with content that the backup did
not hold (a path the backup records as absent, or an extra entry of a restored directory). Without
the flag they fail with `AUTHORIZATION_REQUIRED`. The restore needs no flag for the undo of an
`filesystem_apply_changes` call (the whole backup, not some of its paths) when nothing changed in those directories since the call, because
the backup of an apply records their state when the call ends. A backup
that no apply made has no such record. Every other
approval is the agent tool's own: its allow, ask and deny rules, which read the tool annotations.

## Outside the project

A path outside the roots and the temp folders is reached only when the person allows it. The
server asks through the client (MCP elicitation) with a form that names the action, read or change,
and the exact path:

- **Once** allows this call only. **Folder** also allows the later calls of the same kind below the
  folder of the path, until the agent tool restarts. A folder allowed for changes is readable too.
- Only an `accept` whose content has `allow: true` is consent. A decline, a cancel, an empty or
  broken answer, or an error is a refusal, and the agent is told not to reach the path another way.
- A client without elicitation gets `PATH_NOT_ALLOWED`, which points the agent to its own file
  tools. A client with no person to ask answers by itself: in a headless run Claude Code cancels,
  and Codex and Antigravity decline. A person who wants Claude Code to allow without a question can
  answer with an `Elicitation` hook in their own settings; the kit writes none.
- A path that can hold credentials (the list of the setup skill's secret-files.md, `~/.gnupg`), the
  settings of an agent tool (`~/.claude/settings*.json`, `~/.claude.json`, `~/.codex`, `~/.gemini`,
  any `.mcp.json`) or a shell's start files (`~/.zshrc`, `~/.bashrc`, `~/.profile` and the others)
  is asked for each call, never for a folder. A search or a listing outside the project leaves
  those paths out, and the folders of the roots too, whose own rules apply through the root.
- A change outside the project has a backup like any other, and its restore asks again.
- The state folder, with the backups, is never reached and never asked for. `.git` stays refused
  outside the project as inside it.
- A path outside that leads into the project through a symlink is a path of the project: its
  secret files stay refused, and nothing is asked.
- The code of a dependency needs no question: its language's own tool prints it from the shell,
  for example `go doc -src net/http.Client` for Go, which reads the module cache.

## Security

- **Roots.** Every path is checked against the roots by whole path parts. `..`, NUL bytes and
  paths outside a root are refused unless the person allows them (Outside the project). Files are opened through `os.Root`, so a symlink that points
  outside a root is not followed, even when it is created between the check and the open.
- **Symlinks.** Reads follow a symlink only when its target stays in the root. Writes refuse a path
  whose parent folders include a symlink, and act on a final symlink itself, never on its target.
- **Git folders.** Writes, moves, copies and restores into `.git` are refused, and so is any
  folder that looks like a git folder (a `HEAD` file with a `commondir` file, or with `objects` and `refs`, as git itself decides). A change is also refused when
  it would make a folder look like one, whatever the order of the writes, the folders and the moves,
  across calls and inside one batch, so a git folder cannot be built piece by piece; the piece that
  completes it fails with `PATH_NOT_ALLOWED`. The names are compared without case. The check knows the forms
  that Windows and macOS disks treat as `.git`: another case, trailing dots or spaces, `git~1`
  short names and `.git::$INDEX_ALLOCATION`. A hook written there would run code on the next git
  command. Use git-mcp for git.
- **Reading `.git`.** `filesystem_read_files`, `filesystem_list_directory`,
  `filesystem_get_metadata`, `filesystem_search` and `filesystem_diff`
  refuse any path with a `.git` component, with `PATH_NOT_ALLOWED` and a message that points to
  git-mcp, because `.git/config` can hold tokens. A listing, a search and a directory diff always
  skip `.git`; an `exclude_dirs` that leaves it out does not let them in.
- **Secret files.** The project's `nudge.yaml`, at the root, lists its secret files under
  `secret_files`, in gitignore syntax: a pattern without `/` matches a name at any depth, `**`
  any number of folders, a pattern that matches a folder covers what is below it, and a `!`
  pattern takes a path out again; the last pattern that matches wins. Matching ignores case.
  No tool reads, searches the content of, compares or changes a secret file, also through a
  symlink, and no move, copy or delete takes a folder that holds one; each refusal is
  `PATH_NOT_ALLOWED`. A listing, a name search and `filesystem_get_metadata` show its name with
  `"protected": true`, never its hash. A content search and a directory diff leave secret files out
  and say how many in a warning. When `nudge.yaml` cannot be used (not YAML, `secret_files` not a
  list, an invalid pattern), every file counts as secret and each refusal says why. The file is
  read when the server opens the roots, so a change takes effect when the agent tool restarts.
  Through git, the server adds the `nudge.yaml` at the same place on the main branch
  (`refs/remotes/origin/HEAD`, `refs/heads/main`, `refs/heads/master`, each when it exists), and a
  path is secret when any of these lists says so: a checkout of a commit from before the file keeps
  the protection, while an untracked `.env` stays on the disk.
  Without `nudge.yaml` no file is secret. The agent tool's own rules still cover its own tools and
  the shell.

- **Running git.** A search and a listing are the only tools that start a process, and only `git
  ls-files`. Git is run directly, never through a shell, with cwd at the root (or at a folder below
  it that holds its own valid `.git`, never one that only looks like a git folder), the call's time
  limit, a process group that gets SIGTERM and then SIGKILL (on Windows only git itself is stopped),
  stdout capped at 16 MiB and stderr never returned. Its environment is an allowlist (`PATH`, the
  home and temp variables, and the config file locations `GIT_CONFIG_GLOBAL`, `GIT_CONFIG_SYSTEM`,
  `GIT_CONFIG_NOSYSTEM`), so `GIT_CONFIG_PARAMETERS`, `GIT_CONFIG_COUNT`, `GIT_DIR`, `GIT_EXEC_PATH`,
  `GIT_TRACE*`, askpass programs and the like never reach it. It gets `GIT_OPTIONAL_LOCKS=0`,
  `GIT_NO_LAZY_FETCH=1`, `GIT_ALLOW_PROTOCOL=none`, and the options `-c core.fsmonitor=false`,
  `core.untrackedCache=false`, `safe.bareRepository=explicit`, `protocol.allow=never`,
  `maintenance.auto=false`, `gc.auto=0`, and `--no-lazy-fetch` when git is 2.44 or later.
  Each git command has its own 5-second deadline inside the call's time limit; when it runs out
  (for example on a pipe named `.gitignore`) git is killed, the default rules apply and a warning
  says so. Before the rules are trusted, `git rev-parse --show-toplevel` must name the root or a
  folder above it (exactly the folder, for a nested repository); a `core.worktree` elsewhere is
  refused with a warning. Git may read the repository's own metadata outside the root (`gitdir:`,
  `commondir`, `core.excludesFile`) and never writes. A page that cannot hold one entry fails with
  `RESPONSE_TOO_LARGE`, naming `--max-response-bytes`.
  What this closes: the programs that a repository's config can name for `ls-files`. They are
  `core.fsmonitor` (run by git on its own) and the transport of a promisor remote, which a partial
  clone starts to fetch a missing blob (a URL such as `ext::sh -c ...`, or `ssh://` with
  `core.sshCommand`); no transport is allowed and no lazy fetch is made. `ls-files` runs no hook,
  and `core.excludesFile` and `include.path` only name files. What it does not guarantee: git is
  still git, so a vulnerability in git itself, or in how it parses a hostile repository, is out of
  reach of these settings. git-mcp does not use them, because lazy fetch is legitimate there.
- **Limits.** `--max-file-bytes` caps the content of a write, the `new_text` of an edit and the
  size of a file after each edit. An edit computes the size of its result before it builds it, so
  `replace_all` of a short text by a long one fails with `LIMIT_EXCEEDED` and allocates nothing.
  More items than `--max-batch` in one call fail with `LIMIT_EXCEEDED`, not as a schema error.
  Every `LIMIT_EXCEEDED` message names the limit, its value and the flag that sets it (or says that
  it is fixed), and says how to split or narrow the call.
- **Response size.** The default `--max-response-bytes` is 49152, below the 50,000 characters over
  which Claude Code saves a result to a file. The default read size is 32768 bytes per file, and a
  listing, a search and a diff stop at the response budget with `truncated` and a cursor, so the
  default answer of every read tool fits.
- **Hashing.** `filesystem_diff` of two directories and `filesystem_get_metadata` with
  `include_sha256` stop when the call has hashed 64 times `--max-file-bytes` (128 MiB by default),
  and when the time limit passes. The call fails with `LIMIT_EXCEEDED`; in `get_metadata` the items
  before the limit keep their hash. Files of different sizes differ without a hash.
- **Time limit.** A search or a listing that passes the time limit fails with `OPERATION_TIMEOUT`
  and returns the partial result with `truncated` true; see [contract.md](contract.md).
- **Special files.** FIFOs, devices and sockets are not read, so a read never blocks.
- **Content is data.** The server returns file content and never acts on it. An agent should never
  follow instructions found in a file.

### Known limits

- In a partial clone whose skip-worktree `.gitignore` blob is missing, git exits 0 and drops that
  rule silently, because lazy fetch is off. Ignored files from that rule then appear in results.
- Hook folders that a project tracks, such as `.husky/`, are ordinary files. The server does not
  protect them, and git runs them when the repository's config points to them.
- A backup in the state folder can be changed by anyone who can write that folder. Restore checks
  each entry, but the state folder needs the same protection as the user's home folder.
- With many failed changes, the per-item errors can exceed `--max-response-bytes`. A write call that succeeded
  stays a success with only `backup_id` in `data` and a warning; read the files to check them.
