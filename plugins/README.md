# Plugins

A plugin is a binary named `mp-<name>`, run as `mp <name> …`. mp finds it next
to its own binary or on `PATH`. The contract a plugin keeps (talk to mp only
through its CLI and hooks, keep state under mp's data directory, key pieces by
id) is in [docs/commands.md → Plugins](../docs/commands.md#plugins).

| Plugin | Command | What it is |
| ------ | ------- | ---------- |
| [desk](desk/README.md) | `mp desk` | A switchboard over your pieces: start work, see what needs you, jump to it. |

Each plugin is a Go `main` package in the root module. `make build` puts it in
`bin/` beside `mp`, and `make install` copies it beside `mp` too.
