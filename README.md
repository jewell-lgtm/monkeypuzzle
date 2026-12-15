# monkeypuzzle

**Solve big problems one piece at a time.**

Monkeypuzzle (`mp`) manages pieces of work in Git. Each piece gets a branch and its own worktree. Switch by name and leave uncommitted changes where they are.

## Why?

- **Stacked pieces.** Build on another change with `mp create --parent`. Preview updates with `mp stack sync`.
- **Shell hooks.** Install dependencies when a piece starts or run tests before a merge.
- **One CLI for humans and scripts.** Use the interactive picker in your terminal or pipe JSON into a script.

Two optional plugins are planned. The [Git Forge Plugin](docs/git-forge.md) will add `mp pr` for GitHub and GitLab. The [Machines Plugin](docs/remote-development.md) covers remote work over SSH and the optional `mp-server` registry. The CLI currently handles SSH and forge commands directly. Deploy the registry separately.

## How does this differ from git-town?

Both stack branches: git-town with `git town append`, mp with `mp stack`. The difference is the working copy. git-town switches branches in one working directory; mp gives every piece its own worktree, so pieces sit side by side and you move between them without stashing. mp also fires a hook at every lifecycle transition.

## Quick start

```bash
brew install jewell-lgtm/tap/monkeypuzzle   # or: go install github.com/jewell-lgtm/monkeypuzzle/apps/mp@latest
eval "$(mp shell-init zsh)"                 # add to ~/.zshrc: mp moves your shell into the worktree

cd path/to/your/repo
mp init                        # first run: pick a multiplexer (none), then project name + Git forge

mp create --name add-login     # choose Switch to add-login in a plain terminal
# ... do the thing, commit ...
mp merge --local               # in a repo that allows local merges
mp done                        # remove the worktree, back to the main repo
```

To open pieces in your editor: `mp config set open_command 'code {path}'`, then `mp open add-login`.

Put setup and cleanup scripts in `.monkeypuzzle/hooks/`. See [hooks](docs/workflow.md#hooks) for the list and recipes.

## Commands

| Command | What it does |
| --- | --- |
| `mp init` | Register a repo or refresh its scaffolding |
| `mp branch` / `branches` | List mp-managed branch layers; create/delete compose the current piece stack |
| `mp worktree` / `worktrees` | Piece-storage and lifecycle view; TTY culling picker, non-TTY JSON inventory |
| `mp piece` / `pieces` | Noun-oriented piece surface: `show`, `list`, `create`, `adopt`, `sync`, `merge`, `done`, `abandon` |
| `mp create` | New branch + worktree (`--name` or `--prompt`; `--parent` to stack) |
| `mp switch [target]` | Go to a piece or branch by name; adopts an existing branch, or creates with `--create` |
| `mp` / `mp go` | Picker over this repo's pieces / across every project |
| `mp open [target]` | Open a worktree in your editor or a new terminal |
| `mp list` | Show pieces as a tree (`--all` for every project) |
| `mp stack append` / `prepend` | Add a branch above the current tip / a piece below the current one |
| `mp stack sync` | Propagate main and each parent down the stack (preview; `--apply`) |
| `mp stack status` | The stack tree, PR state, and drift vs the forge (`show` and `list` aliases; `stacks` plural accepted) |
| `mp update` / `mp sync` | Merge main / the parent into the current piece |
| `mp merge` | Merge the piece into main |
| `mp done` | Remove the worktree after merge (refuses unmerged; `--force`) |
| `mp abandon` | Remove an unmerged piece |
| `mp settle [piece]` | Remove a published piece from your private registry; leaves Git and workflow state alone |
| `mp cleanup` | Remove every merged piece (preview; `--apply`) |
| `mp doctor` | Check this machine's setup |

See [docs/commands.md](docs/commands.md) for the full reference.

## Integrations

Everything beyond the workflow is opt-in: `mp open` for your editor, `mp shell-init` for your shell, tmux/zellij/cmux/herdr sessions per piece, coding-agent status and an MCP server, remote boxes over ssh, and a web dashboard. See [docs/integrations.md](docs/integrations.md).

## Docs

- [Getting started](docs/getting-started.md) — install + first piece
- [Atoms and workflows](docs/atoms.md) — the formal object model, noun commands, invariants, and workflow compositions
- [Workflow guide](docs/workflow.md) — the lifecycle, stacking, hooks and recipes
- [Commands reference](docs/commands.md) — flags, example inputs
- [Integrations](docs/integrations.md) — editors, shells, multiplexers, coding agents
- [Desk](docs/desk.md) — delegate tasks and work through agents waiting on you with `/unstick`
- [Remote development](docs/remote-development.md) — drive a project on another machine over ssh, or place single pieces on a box (`mp create --remote`)
- [Architecture](docs/architecture.md) — how it's built
- [Self-hosting](docs/self-hosting.md) — run the server on your own infra via Helm
- [Piece registry](docs/server-tracking.md) — mp-server across machines and developers, private accounts and opt-in publication
- [Contributing](docs/contributing.md) — dev setup, testing philosophy

## Contributing

I encourage you to [fork Monkeypuzzle](https://github.com/jewell-lgtm/monkeypuzzle/fork) and try your fix in your own workflow. If you’d like to see the change in Monkeypuzzle, please [open a feature request](https://github.com/jewell-lgtm/monkeypuzzle/issues/new) rather than submitting a pull request. See the [contributing guide](docs/contributing.md) for setup and testing.

## License

Per-component — see [LICENSING.md](LICENSING.md).

- CLI, MCP server, and tmux plugin: MIT ([LICENSE](LICENSE))
- Server (`apps/mp-server`, `internal/server`): source-available under FSL-1.1-MIT

The "Monkey Puzzle" name and logos are trademarks — see [TRADEMARK.md](TRADEMARK.md).
