#!/usr/bin/env bash
# Read-only. The popup remains usable before fzf, jq or mp is installed.
set -eu
cat <<'CONFIG'
# Optional shortcuts for ~/.config/herdr/config.toml
# m Monkeypuzzle picker · a add a piece · u unblock an agent
# Copy the blocks you want, then run herdr config check.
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
CONFIG
if [[ -t 0 && -t 1 ]]; then
	printf '\nPress Enter to close.'
	read -r _ || true
fi
