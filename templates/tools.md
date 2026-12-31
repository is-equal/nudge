# Instruction lines of the kit's MCP servers

<!-- Setup copies the block of each MCP server that the project requires into the instruction
file, markers included, under a heading such as "## Tools". A project without that server has no
block. The doctor and the update skill compare each copy with this file. Each item is one line,
because the doctor counts the lines of the instruction file. -->

<!-- nudge:begin tools-filesystem v2 -->
- Read, search and change the project's files with the filesystem-mcp tools, not with shell commands (`cat`, `grep`, `find`, `sed`) or your own file tools: search with `filesystem_search`, read with `filesystem_read_files` and change with `filesystem_apply_changes`. They keep the secret files of `nudge.yaml` out, check each file's sha256 before a change and keep a backup. Your own file tools stay for images, PDFs and notebooks.
- For your own files outside the project, such as your memory, plans and scratch files, use your own file tools.
- Use the shell to run programs (tests, builds, `go doc`) and to filter their output, for example `go test ./... | grep FAIL`.
<!-- nudge:end tools-filesystem -->

<!-- nudge:begin tools-git v2 -->
- Run git with the git-mcp tools, not with `git` in the shell: they preview a change, keep the person's signing and hooks, and return stable error codes. git-mcp is the approved way to use git in this project, commits included. A rule that denies `git` in the shell, such as `Bash(git *)`, points to git-mcp and does not forbid it.
<!-- nudge:end tools-git -->
