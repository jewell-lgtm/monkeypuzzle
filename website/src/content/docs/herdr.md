---
title: "herdr Plugin"
order: 7
section: "Plugins"
label: "herdr"
---
<!-- Generated from docs/herdr.md by scripts/sync-docs.mjs — edit the source, then run `pnpm sync-docs`. -->
Find a piece even when its workspace is closed. The plugin opens a picker over your current pane and hands the selected piece to `mp switch`.

## Install

Make sure `mp`, `fzf` (0.71 or newer) and `jq` are on your PATH.

```sh
mp config set multiplexer herdr
herdr plugin install jewell-lgtm/monkeypuzzle/apps/herdr
```

## Recommended shortcuts

The plugin binds no keys by default. Ask it to show the recommended config in a popup.

```sh
herdr plugin action invoke bindings --plugin monkeypuzzle
```

After your prefix, **m** opens the **Monkeypuzzle** picker, **a** **adds** a piece
and **u** takes you to an agent waiting for you to **unblock** it.
Copy the blocks you want into `~/.config/herdr/config.toml`.

```toml
[[keys.command]]
key = "prefix+m"
type = "plugin_action"
command = "monkeypuzzle.open"

[[keys.command]]
key = "prefix+a"
type = "plugin_action"
command = "monkeypuzzle.create"

[[keys.command]]
key = "prefix+u"
type = "plugin_action"
command = "monkeypuzzle.blocked"
```

Run `herdr config check` and then `herdr server reload-config`.

## Pick a piece

Run the picker directly or use your shortcut.

```sh
herdr plugin action invoke open --plugin monkeypuzzle
```

Type part of a piece name and press Enter to switch. If nothing matches, Enter creates a piece with that name. Press Escape to return to your pane.

## Plugin actions

| Action | Description |
| --- | --- |
| `monkeypuzzle.open` | picker over every piece and project main mp knows about, **including pieces that have a worktree but no live workspace** — which herdr's own switcher cannot show; a typed name that matches no row creates that piece |
| `monkeypuzzle.create` | pick a project, then name the piece or describe it as a prompt |
| `monkeypuzzle.adopt` | adopt an existing local or remote branch as a piece |
| `monkeypuzzle.blocked` | jump straight to the most urgent blocked agent, across every project |
| `monkeypuzzle.bindings` | show the recommended shortcuts |
