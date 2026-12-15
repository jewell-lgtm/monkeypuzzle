#!/usr/bin/env bash
# monkeypuzzle tmux plugin entry point.
#
# Loading the plugin never reserves a key unless @monkeypuzzle-key was set.
# Keep the suggested config available even outside a running tmux server.
if [[ "${1:-}" == "--bindings" ]]; then
	cat <<'CONFIG'
# ~/.config/tmux/tmux.conf — before loading the plugin or starting TPM
set -g @monkeypuzzle-key 'P'
# After your prefix, press P (Pieces), then:
# p picker · c create · g go to branch · a agents · b blocked · t toggle sidecar · m menu
# Reload with: tmux source-file ~/.config/tmux/tmux.conf
CONFIG
	exit 0
fi

CURRENT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]:-$0}")" && pwd)"

# tmux_opt prints a user @option value, falling back to a default.
tmux_opt() {
	local value
	value="$(tmux show-option -gqv "$1")"
	if [[ -n "$value" ]]; then
		printf '%s' "$value"
	else
		printf '%s' "$2"
	fi
}

table_key="$(tmux_opt '@monkeypuzzle-key' '')"
if [[ -z "$table_key" ]]; then
	tmux display-message "mp: no shortcuts enabled. To opt in, add set -g @monkeypuzzle-key 'P' before the plugin in ~/.config/tmux/tmux.conf"
	exit 0
fi
mp_bin="$(tmux_opt '@monkeypuzzle-bin' 'mp')"
width="$(tmux_opt '@monkeypuzzle-popup-width' '80%')"
height="$(tmux_opt '@monkeypuzzle-popup-height' '70%')"

# prefix + table key enters the monkeypuzzle key table; the next key fires one
# binding below and drops back to the root table.
tmux bind-key "$table_key" switch-client -T monkeypuzzle

# popup binds a monkeypuzzle-table key to a script in a display-popup. -E
# closes the popup when the script exits; -d gives the script the active
# pane's cwd, which scopes project detection to where you're working.
popup() {
	tmux bind-key -T monkeypuzzle "$1" display-popup -E -w "$width" -h "$height" \
		-d '#{pane_current_path}' \
		"MP_PLUGIN_BIN='$mp_bin' bash '$CURRENT_DIR/scripts/pane.sh' '$2'"
}

popup p switch.sh # pick a piece / project main session
popup c create.sh # create a new piece
popup g go to branch.sh # paste a branch/piece name: switch, adopt, or create
popup a agents.sh # pick a live agent, focus its pane

# Jump straight to the first blocked agent — no picker, no popup.
tmux bind-key -T monkeypuzzle b run-shell \
	"MP_PLUGIN_BIN='$mp_bin' '$CURRENT_DIR/scripts/blocked.sh' '#{pane_current_path}'"

# Toggle the sidecar shell split in the current piece.
tmux bind-key -T monkeypuzzle t run-shell \
	"'$CURRENT_DIR/scripts/sidecar.sh' '#{pane_id}' '#{pane_current_path}'"

# Cheat sheet: show this table's bindings.
tmux bind-key -T monkeypuzzle m list-keys -T monkeypuzzle
