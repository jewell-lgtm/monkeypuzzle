---
title: "Getting Started"
order: 0
section: "Guides"
label: "Getting started"
---
<!-- Generated from docs/getting-started.md by scripts/sync-docs.mjs — edit the source, then run `pnpm sync-docs`. -->
## Prerequisites

- **Git**
- **Go 1.26+**, only if you build from source

A multiplexer (tmux, zellij, cmux, herdr) is optional; see
[Integrations](/docs/integrations/#multiplexers). If you want each piece to get
its own workspace with agent status tracked per pane, start with
[herdr](/docs/integrations/#herdr) — it needs no setup beyond
`mp config set multiplexer herdr`.

## Installation

### Homebrew

```bash
brew install jewell-lgtm/tap/monkeypuzzle
```

Homebrew and the [release archives](https://github.com/jewell-lgtm/monkeypuzzle/releases)
include `mp`, `mp-mcp` and `mp-desk`. To coordinate agents, follow the
[Desk setup guide](/docs/desk/#set-up-desk).

### CLI only via go install

```bash
go install github.com/jewell-lgtm/monkeypuzzle/apps/mp@latest
```

### From source

```bash
git clone https://github.com/jewell-lgtm/monkeypuzzle.git
cd monkeypuzzle
make install                # installs mp, mp-mcp and mp-desk in ~/.local/bin
export PATH="$HOME/.local/bin:$PATH"
```

## Set up your shell

Load the shell wrapper, so that `mp create` and `mp switch` move your
shell into the piece's worktree instead of only printing its path:

```bash
echo 'eval "$(mp shell-init zsh)"' >> ~/.zshrc   # bash: ~/.bashrc
exec zsh
```

For fish, add `mp shell-init fish | source` to `~/.config/fish/config.fish`.

Check the result:

```bash
mp doctor
```

`mp doctor` reports the config, multiplexer, shell wrapper, opener and, inside
a repo, whether it's an mp project and whether `gh`/`glab` is authenticated.

## Initialize a project

In an existing Git repo, run

```bash
cd path/to/your/repo
mp init
```

On first use mp asks which multiplexer you use; the default, `none`, is the
plain-terminal setup this guide uses (`mp config set multiplexer …` changes it
later). The wizard asks for a project name and creates `.monkeypuzzle/`
with the project config and a `.gitignore` for the piece worktrees, and
registers the project so `mp go` can find it.

The current wizard asks which Git forge you use, GitHub or GitLab. Accept the
default for a local project. You can follow this guide without signing in or
installing either service's CLI. The [Git Forge Plugin](/docs/git-forge/)
adds the `mp pr` command.

For scripts or CI, supply the current wizard fields explicitly.

```bash
mp config set multiplexer none   # the first-run choice, once per machine
mp init --name myproject --pr-provider github
echo '{"name":"myproject","pr_provider":"github"}' | mp init
mp init --schema | jq '.name = "custom-name"' | mp init
```

## Your first piece

Try this in a repo where you can merge into main locally. If your team
requires review, follow its process before cleanup instead.

```bash
mp create --name my-feature   # choose Switch to my-feature, then run the printed cd command if needed

# ... make your changes, commit ...

mp merge --local              # squash into main in the main checkout
mp done                       # remove the worktree now it's merged
```

`mp done` refuses a piece that isn't merged; `mp done --force` removes the
worktree anyway and keeps the branch. When the worktree you're standing in is
removed, the shell wrapper takes you back to the main repo.

To install dependencies when you create a piece, see [Per-piece dev setup](/docs/workflow/#per-piece-dev-setup).

## Getting around

```bash
mp                            # picker over this repo's pieces and branches
mp go                         # picker across every registered project
mp switch my-feature          # straight to a piece or branch by name
mp open my-feature            # open the worktree in your editor
```

`mp open` needs an opener. Set one once:

```bash
mp config set open_command 'code {path}'   # or cursor, zed, idea, …
```

Without the shell wrapper, `cd "$(mp switch my-feature)"` does the same as
`mp switch my-feature`.

## Next steps

- [Workflow guide](/docs/workflow/): [stacking](/docs/workflow/#stacking) pieces, gates, hook recipes
- [Commands reference](/docs/commands/): every flag and JSON shape
- [Integrations](/docs/integrations/): editors, [herdr](/docs/integrations/#herdr), tmux and other multiplexers, coding agents
- [Machines Plugin](/docs/remote-development/) — drive a project on another machine, or place single pieces on a box with `mp create --remote`
