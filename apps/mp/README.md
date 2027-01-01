# mp — the monkeypuzzle CLI

Each piece has a branch and a Git worktree. Use `mp stack` to keep dependent
changes in sync. The planned [Git Forge Plugin](../../docs/git-forge.md)
will add `mp pr`. The [Machines Plugin](../../docs/remote-development.md)
will manage worktrees on other machines. Both features are built in today.

Every command takes flags, stdin JSON, or runs interactively; `--schema` prints
the JSON shape. Same surface for humans and agents — there is no separate agent
mode.

MIT. Build with `make build` (→ `bin/mp`). Fuller docs: [root README](../../README.md) and [docs/](../../docs).

The formal noun surface (`branch`, `worktree`, `piece`, `stack`, and
their plural aliases) and the workflows composed from it are specified in
[Atoms and workflows](../../docs/atoms.md).

`mp ask "Which option should I use?"` records a question for the human on
the current piece. Use `--piece` to select a piece, `--show` to read the
question, and `--clear` to remove it. Automation can pipe JSON into
`mp ask` and read `needs_human` from `mp list --json` or
`mp piece show --json`. [Command reference](../../docs/commands.md#mp-ask)

`mp tracking report|list|identity` provides explicit, opt-in progress tracking
through mp-server; `mp settle` removes a published piece from that registry
without touching its local workflow. Normal commands remain independent of the server. See
[server tracking](../../docs/server-tracking.md) for setup and the prototype's limits.
