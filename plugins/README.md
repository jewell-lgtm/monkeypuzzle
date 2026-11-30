# Plugins

A plugin is a binary named `mp-<name>`, run as `mp <name> …`. mp finds it next
to its own binary or on `PATH`. Every plugin here ships with mp and is off
until `mp plugin enable <name>`; `mp plugin list` shows which are on. The contract a plugin keeps (talk to mp only
through its CLI and hooks, keep state under mp's data directory, key pieces by
id) is in [docs/commands.md → Plugins](../docs/commands.md#plugins).

| Plugin | Command | What it is |
| ------ | ------- | ---------- |
| [desk](desk/README.md) | `mp desk` | A switchboard for delivering messages to and from agents running in separate pieces. |

Each plugin is a Go `main` package in the root module, at `plugins/<name>/`
with a `main.go`. `make build` and `make install` pick up every such directory
and put `mp-<name>` beside `mp`; the release archive lists each plugin by name
in `.goreleaser.yaml`.
