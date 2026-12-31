# Response contract and configuration

git-mcp and filesystem-mcp share this contract. The code is in
[`internal/contract/`](../internal/contract/). Each server's own tools are in
[git-mcp.md](git-mcp.md) and [filesystem-mcp.md](filesystem-mcp.md).

## Envelope

Every tool call returns the same envelope, both as MCP `structuredContent` and as JSON text, so
any client and any model read the same result.

```json
{
  "success": false,
  "operation": "filesystem_apply_changes",
  "operation_id": "op_8f31a2c94d0e7b15",
  "summary": "2 of 3 changes applied",
  "data": { "semantics": "independent", "results": ["..."] },
  "warnings": [],
  "errors": [
    {
      "code": "CONCURRENT_MODIFICATION",
      "message": "change 1: the file changed since you read it; read it again and redo the change",
      "retryable": true,
      "requires_user_action": false,
      "target": "src/c.go"
    }
  ]
}
```

| Field | Meaning |
|---|---|
| `success` | True only when the whole call succeeded. A batch with one failed item is false. |
| `operation` | The tool name. |
| `operation_id` | Present on every tool that can change something, also when the call fails schema validation. It identifies the call in the audit log. It is not an authorization. |
| `summary` | One short sentence. |
| `data` | The tool's result, or `null`. |
| `warnings`, `errors` | Always arrays, possibly empty. |

### Time limit and cancel

When the time limit passes or the client cancels, the call always fails with `OPERATION_TIMEOUT` or
`OPERATION_CANCELLED`, even when the tool stopped cleanly and returned what it had found. A search
or a listing that stopped early is never a success with fewer results. Its `data` keeps the partial
result with `truncated` true. A cancelled call returns to the client only if the client still waits,
so the audit log has the outcome in every case.

### Response over the size limit

When a response passes `--max-response-bytes`:

- A read-only tool fails with `RESPONSE_TOO_LARGE` and no `data`, because the agent did not get what
  it asked for. Ask for less.
- A tool that changes something and succeeded stays a success, because a failure would make the
  agent repeat a change that is done. `data` drops to the essentials of the tool, for example
  `backup_id`, or to `null`, and `warnings` gets a `RESPONSE_TOO_LARGE` entry. Read the state with a
  read tool before you do anything else.
- A write tool never changes `success` because of size. A partly applied batch keeps its errors, and
  `data` holds the essentials (for filesystem-mcp the `backup_id` and, for each change, `index`,
  `success` and `error_code`). `RESPONSE_TOO_LARGE` is only a warning, and it does not say that the
  operation failed.

A batch says how it behaves in `data.semantics`: `independent` (each item on its own) or
`all_or_nothing` (the server reverts the applied items when one fails). Each item has its own
`success` and, on failure, `error_code` and `error_message`.

## Error codes

The codes are stable. An agent branches on `code`, never on `message`. `retryable` and
`requires_user_action` take the defaults below unless a tool says otherwise.

| Code | Retryable | Needs the person | Meaning |
|---|---|---|---|
| `INVALID_ARGUMENT` | no | no | An argument breaks the schema or a rule of the tool. Unknown fields are rejected. |
| `INVALID_PATH` | no | no | The path is malformed, for example it holds a NUL byte. |
| `PATH_NOT_ALLOWED` | no | yes | The path is outside the configured roots, or escapes them through `..` or a symlink, or filesystem-mcp refuses a read or a write inside `.git`. |
| `REPOSITORY_NOT_FOUND` | no | no | The directory is not inside a git repository. |
| `AMBIGUOUS_TARGET` | no | no | More than one target fits, such as two roots or two remotes. The message lists them. |
| `PERMISSION_DENIED` | no | yes | The operating system refused the access. |
| `AUTHORIZATION_REQUIRED` | no | yes | The server configuration disables this operation; only the person can enable it. |
| `SIGNATURE_AUTHORIZATION_REQUIRED` | yes | yes | Commit or tag signing failed or was not approved, for example a 1Password prompt. |
| `REMOTE_AUTHENTICATION_FAILED` | yes | yes | The remote refused the credentials. |
| `RESOURCE_NOT_FOUND` | no | no | The file, ref, commit or backup does not exist. |
| `RESOURCE_ALREADY_EXISTS` | no | no | The target exists and the call did not allow overwriting it. |
| `CONTENT_MISMATCH` | no | no | The content is not what the call expected, such as an `old_text` that is not in the file. |
| `CONCURRENT_MODIFICATION` | yes | no | The state changed after the preview, or a file changed since the agent read it (its `expected_sha256` is stale), or another process holds a lock, such as git's `index.lock`; read or preview again, or retry. |
| `INVALID_STATE` | no | no | The current state does not allow the operation, such as nothing to commit. |
| `GIT_CONFLICT` | no | no | The operation stopped on conflicts; the data lists the files. |
| `GIT_COMMAND_FAILED` | no | no | git failed for another reason, such as a hook; the message has its short output. |
| `UNSUPPORTED_CONTENT` | no | no | The file is binary or not UTF-8. |
| `LIMIT_EXCEEDED` | no | no | The request is over a configured limit, such as `--max-batch`, `--max-file-bytes` or the hashing limit. The message names the limit, its value and the flag that sets it, and says how to split or narrow the call. |
| `RESPONSE_TOO_LARGE` | no | no | The response would pass `--max-response-bytes`; ask for less. For a write that succeeded it is only a warning (see above). |
| `OPERATION_TIMEOUT` | yes | no | The call passed its time limit, so its result may be incomplete; check the state before a retry. filesystem-mcp also uses it when the lock of the project stays taken until the time limit; nothing was changed then. |
| `OPERATION_CANCELLED` | yes | no | The client cancelled the call; its result may be incomplete. |
| `INTERNAL_ERROR` | no | yes | A server defect; the details are in its log, not in the response. |

## Configuration

Both servers take these flags. Each server adds its own (see its page).

| Flag | Default | Effect |
|---|---|---|
| `--root DIR` | from the client | An allowed directory. Repeat it for several roots. Without it, the first call takes the project folder from the client (see below). |
| `--profile read\|write` | `write` | `read` registers only the read-only tools. |
| `--allow-destructive` | off | Enables operations that may lose data, such as a forced push or a recursive deletion. |
| `--timeout` | `60s` | The time limit of one call. Some tools have a longer one. |
| `--max-response-bytes` | `49152`, lower for some clients | The size limit of one response. Claude Code saves a text result over 50,000 characters to a file instead of showing it, so the default stays below that. Without the flag, a client with a lower limit of its own lowers it (see below). |
| `--state-dir` | the user cache folder + `nudge/<server>` | The server's own files, such as backups and the lock. filesystem-mcp keeps them under `<state-dir>/<hash of the sorted real root paths>/`, so each project has its own. git-mcp keeps the repository locks in `<state-dir>/repo-locks/` and the backups of `git_restore_files` in `<state-dir>/backups/<hash of the repository>/`. It is never inside a root. |
| `--version` | | Prints the version to stderr. |
| `--expect-version` | none | The lowest server version that the plugin needs; an older server warns once (see below). |

### The project folder from the client

The nudge plugins start each server without `--root`, because a plugin cannot name the project
folder on every agent tool. The first tool call then binds the roots, once, from the client:

1. the roots that the client answers to `roots/list`. Antigravity answers with the workspace. On
   the 2026-07-28 protocol the server asks through an input request of the call, and on an older
   one through `roots/list` itself;
2. else the folder of the session that Codex sends in the call's `_meta`, under
   `codex/sandbox-state` (`sandboxCwd`). The server advertises that experimental capability only
   when it has no `--root`.

The Claude Code plugin passes `--root` from `CLAUDE_PROJECT_DIR`. Both sources come from the agent
tool, not from the model. The server refuses the home folder and the filesystem root as the
project folder, because a client started outside a project would hand over every file of the
person. A call with no source fails with `INVALID_STATE` and asks for `--root`; the next call tries
again. Once bound, the roots stay until the server exits: a Codex call whose session folder is
outside them fails with `INVALID_STATE`.

### The version the plugin expects

The nudge plugins start the installed binary by name, with `--expect-version` set to the lowest
server version that the plugin needs, because the person installs and updates the binaries apart
from the plugin. A plugin raises it only when it starts to need a newer server, so a release that
changes no server asks no one to update. When the server is older, the first response carries a warning that asks the agent to tell the person to
run the nudge install script again and restart the agent tool. A server built from a checkout
(`dev`) never warns, and the version of a `go install` comes from the module.

### The response limit of each client

Each limit sits below the client's own, so the server ends a page with a clear message before the
client cuts the text without one. The server reads the client's name when it connects. The flag
`--max-response-bytes` replaces these values.

| Client | Limit | The client's own limit (measured on 2026-12-18) |
|---|---|---|
| Claude Code and any other | 49,152 bytes | saves a result over 50,000 characters to a file |
| Codex (`codex-mcp-client`) | 24,576 bytes | keeps about 10,000 tokens and cuts the middle of the rest |
| Antigravity (`antigravity-client`) | 8,192 bytes | the CLI keeps 10 KB inline and saves the rest to a file |

Every tool input schema is plain JSON Schema that strict clients, such as Gemini, accept: no `$ref`,
`$defs`, `oneOf`, `anyOf`, `allOf`, `const` or `not`, no type array, every array has `items`, and every
object has `properties` and `additionalProperties: false`. A test in `internal/conformance` walks the
schemas of both servers and fails on any of these.

Tools carry the MCP annotations `readOnlyHint`, `destructiveHint`, `idempotentHint` and
`openWorldHint`. The agent tool uses them to decide when to ask the person, so the approval
stays with the agent tool, and the server adds only the static limits above.

## Audit log

Each call writes one JSON line to stderr, also a call that fails schema validation: `operation_id`, `tool`, `effect`, `allow_destructive`,
`resources` (paths, refs and remotes the call touched), `success`, `error_codes` and
`duration_ms`. The log never holds arguments, file content, commit messages or credentials.
stdout carries only the MCP protocol.
