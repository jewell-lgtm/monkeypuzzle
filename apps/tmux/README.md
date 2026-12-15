# monkeypuzzle tmux plugin

A lightweight tmux UI for [monkeypuzzle](../../README.md): pop up a fuzzy picker
to **switch between pieces** across every registered project, or **create a new
piece**, without leaving your current pane layout.

It is a thin layer over the `mp` CLI. It reads state with `mp go --json` and renders its own
[fzf](https://github.com/junegunn/fzf) pickers; the switch/create actions call
`mp` through its stateless
API. The plugin exports `MP_TMUX_PLUGIN=1`, which tells `mp` to perform the
tmux `switch-client` / session-create itself (see "Sessions are
interactive-only" in
[Integrations](../../docs/integrations.md#sessions-are-interactive-only)) — so
`mp` stays the single source of truth for session naming.

## Requirements

- `mp` on your `PATH` (or set `@monkeypuzzle-bin`)
- `tmux` (the plugin runs inside it)
- [`fzf`](https://github.com/junegunn/fzf) ≥ 0.71 — the pickers
- [`jq`](https://stedolan.github.io/jq/) — parses `mp ... --json`

## Install

### With [TPM](https://github.com/tmux-plugins/tpm)

The plugin lives in the `apps/tmux` subdirectory of the monkeypuzzle repo, so
point TPM at that subpath:

```tmux
set -g @plugin 'jewell-lgtm/monkeypuzzle'
set -g @monkeypuzzle-subdir 'apps/tmux'   # if your TPM supports subdirectories
```

If your TPM build cannot load a plugin from a subdirectory, use the manual
method below against a local clone.

### Manual

Clone the repo (or use your existing checkout) and source the entry script from
`~/.config/tmux/tmux.conf`:

```tmux
run-shell ~/path/to/monkeypuzzle/apps/tmux/monkeypuzzle.tmux
```

## Key bindings

The plugin binds no keys by default. Run `bash apps/tmux/monkeypuzzle.tmux --bindings`
from the repository to print the suggested settings. To enable them, add this line
to `~/.config/tmux/tmux.conf` **before** the plugin’s `run-shell` line or TPM startup.

```tmux
set -g @monkeypuzzle-key 'P'
```

Reload with `tmux source-file ~/.config/tmux/tmux.conf`. If you already use
`~/.tmux.conf` or `$XDG_CONFIG_HOME/tmux/tmux.conf`, edit and reload that file instead.

Press your prefix, then uppercase **P** for **Pieces**, then **p** for the picker.
Choose a different table key if you already use `P`. Older versions claimed
`prefix m` for the plugin. Reloading leaves existing bindings in running servers
alone, so that shortcut may persist until you start a fresh server.

| Chord (after prefix) | Action                                                        |
| -------------------- | ------------------------------------------------------------- |
| `P p`                | Switch: pick a piece, branch, or main session — or create, finish, or abandon one |
| `P g`                | Go to a branch: paste a name — switch, adopt, or create it    |
| `P c`                | Create: pick a project, name the piece, create + switch       |
| `P a`                | Agents: pick a live agent (blocked first), focus its pane     |
| `P b`                | Jump straight to the first blocked agent — no picker          |
| `P t`                | Toggle a sidecar shell split in the current piece's worktree  |
| `P m`                | Cheat sheet: list these bindings                              |

The switch picker shows `project/piece` rows (plus each project's adoptable
branches) with a preview pane of each piece's `git status` and recent commits.
Each row carries an aligned status badge — `◆ draft` / `◆ in review` from the
piece's locally-stored PR metadata (no forge round-trip), `trunk` for a
project's main row, and `branch` for adoptable branches.

Whatever you type there is a name as much as a filter: `alpha/new-thing` — or
a bare `new-thing` from inside a project — that matches no row creates that
piece on Enter, and `ctrl-o` (`alt-enter`) does the same over a name that does
match. Both are the `mp switch --create` call `P g` makes, so an existing
piece attaches and an existing branch is adopted rather than failing; `ctrl-o`
with nothing typed — or a bare `alpha/`, which keeps alpha — drops into the
full create flow (`P c`). A query that is a filter and not a name (fzf's `^`
`$` `!` `'` operators, two terms, anything `git check-ref-format` refuses) is
turned down instead of handed to git.

The same picker also ends a piece, so culling merged and dead work needs no
separate trip: `ctrl-d` finishes the highlighted piece (`mp done`) and
`ctrl-x` abandons it (`mp abandon`), then the list reloads. Each asks first —
`[y/N/f=force]`, where `f` goes straight past mp's gate — and when the plain
run is refused (the piece isn't merged, the worktree is dirty) it shows mp's
own reason and offers that one escalation rather than dropping you back to a
shell to retype it. Abandon always keeps the branch; use `mp abandon
--delete-branch` for the rest. On a main or branch row the keys say there is
no piece there and do nothing.
The branch jump (`P g`) is repo-aware: it scopes to the project of the current
pane's directory and takes whatever you paste — an existing piece attaches, an
existing local or remote branch is adopted as a piece, and a brand-new name
creates a piece whose branch is the pasted name verbatim (all one
`mp switch --create` call; outside a project it first asks which project). The
create picker pre-selects the project of the current pane's directory; leaving
the name blank lets you describe the piece as a free-form prompt instead
(`mp create --prompt`).

The agent picker (`P a`) reads `mp agent list --json` to build its rows, then
hands the selected agent's id to `mp agent focus <id>` — one mp invocation
does all the resolving and pane-switching. `P b` is the same `mp agent focus
--blocked` call with no picker; since a run-shell binding has no popup to
show anything in, it relays any stderr the call produces to a `tmux
display-message` — "no blocked agents" when there's nothing to do, or the
error verbatim if the call fails outright.

Agents are detected with nothing installed into them: mp recognizes agent
processes in each piece session's panes and reads blocked/working/idle off
the screen. (`mp integration install claude` optionally adds hook-reported
precision — the `done` state and lifecycle hook events.) The sidecar shell is
the escape hatch from keyboard-capturing agent TUIs: one chord to a real
shell in the same worktree, `P t` again from inside it to close it.

## Status line

For ambient awareness without any always-on UI, add the agent summary to your
status line:

```tmux
set -g status-right '#(cd "#{pane_current_path}" && mp agent summary 2>/dev/null) | %H:%M'
```

(The `cd` matters: tmux runs `#()` from the server's own cwd, which is
usually not your project.)

It renders like `🔴1 ⚡2` (blocked first) and prints nothing when no agents
are live.

## Configuration

Set these tmux options before the plugin loads (defaults shown):

```tmux
# set -g @monkeypuzzle-key 'P'           # opt in to shortcuts
set -g @monkeypuzzle-bin 'mp'            # path/name of the mp binary
set -g @monkeypuzzle-popup-width  '80%'
set -g @monkeypuzzle-popup-height '70%'
```

## Development

```bash
make test-tmux          # run the plugin test suite (bash + jq + fzf)
```

The scripts are structured so their `build_*` row-builders can be sourced and
tested in isolation; the switch flow has a `MP_PLUGIN_FILTER` seam that drives
the picker non-interactively for the integration test (`MP_PLUGIN_KEY` names
the key that closed it). See `test/run.sh`.

## Command lookup and startup errors

The plugin keeps tmux's existing `PATH` order, then adds `~/.local/bin`,
`/opt/homebrew/bin`, and `/usr/local/bin`. For another install location,
add it to tmux's environment, or set `@monkeypuzzle-bin` in `~/.config/tmux/tmux.conf`
to the absolute path of `mp` and reload the plugin.

All four picker popups keep failures visible until you press Enter.
Missing-command errors name the command and show the searched `PATH`.
Cancelling a picker still closes it immediately. Direct actions report
missing commands through tmux's status message.
