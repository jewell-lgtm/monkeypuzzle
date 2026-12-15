---
title: "tmux Plugin"
order: 6
section: "Plugins"
label: "tmux"
---
<!-- Generated from docs/tmux.md by scripts/sync-docs.mjs — edit the source, then run `pnpm sync-docs`. -->
Open a picker over your current pane to switch pieces, create one or jump to an agent. You can still run `mp switch` without the plugin.

## Install

Make sure `mp`, `fzf` (0.71 or newer) and `jq` are on your PATH. Run this once per machine.

```sh
mp config set multiplexer tmux
```

Add the following line to `~/.config/tmux/tmux.conf`. Adjust the path to your [Monkeypuzzle checkout](https://github.com/jewell-lgtm/monkeypuzzle).

```tmux
run-shell ~/code/monkeypuzzle/apps/tmux/monkeypuzzle.tmux
```

## Recommended shortcuts

The plugin binds no keys by default. Run `bash apps/tmux/monkeypuzzle.tmux --bindings`
from the repository to print the suggested settings. To enable them, add this line
to `~/.config/tmux/tmux.conf` **before** the plugin’s `run-shell` line or TPM startup.

```tmux
set -g @monkeypuzzle-key 'P'
```

Reload with `tmux source-file ~/.config/tmux/tmux.conf`. If you already use
`~/.tmux.conf` or `$XDG_CONFIG_HOME/tmux/tmux.conf`, edit and reload that file instead.

Press your prefix, then uppercase **P** for **Pieces**, then **p** for the picker.
Use **c** to create, **g** to go to a branch, **a** for agents, **b** for a blocked
agent, **t** to toggle the sidecar or **m** for the menu of bindings.

## Pick a piece

Type part of a piece name and press Enter to switch. If nothing matches, Enter creates a piece with that name. Press Escape to return to your pane.

See the [tmux plugin reference](https://github.com/jewell-lgtm/monkeypuzzle/blob/main/apps/tmux/README.md) for popup sizing, agent status and troubleshooting.
