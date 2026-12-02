#!/usr/bin/env bash
# The popup process starts in the plugin directory. Use the invoking pane
# to resolve the current project and piece.
set -euo pipefail
DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=./helpers.sh
source "$DIR/helpers.sh"
ensure_env
mp="$(mp_bin)"
origin="$(jq -r '.focused_pane_cwd // .workspace_cwd // empty' <<<"${HERDR_PLUGIN_CONTEXT_JSON:-null}")"
piece=""
header="Piece actions"
actions=("s  Switch piece" "g  Go to project or piece" "a  Find agent" "t  Desk topics" "p  Open piece picker")
keys=s,g,a,t,p,q
if [[ -n "$origin" ]]; then
	cd -- "$origin"
	status="$("$mp" status --json </dev/null 2>/dev/null)" || status=null
	piece="$(jq -r 'select(.in_piece == true) | .piece_name // empty' <<<"$status")"
	if [[ -n "$piece" ]]; then
		root="$(jq -er '.repo_root | select(length > 0)' <<<"$status")"
		header="${root##*/}/$piece"
		actions+=("d  Done with this piece" "x  Abandon this piece")
		keys+=,d,x
	fi
fi

choice="$(printf '%s\n' "${actions[@]}" | fzf --disabled --layout=reverse \
	--prompt='Action> ' --header="$header" --expect="$keys")" || picker_exit "$?"
key="$(sed -n '1p' <<<"$choice")"
if [[ -z "$key" ]]; then
	row="$(sed -n '2p' <<<"$choice")"
	key="${row:0:1}"
fi
case "$key" in
	s) [[ -n "$origin" ]] || die 'Cannot locate the invoking pane'; exec "$mp" switch ;;
	g) exec "$mp" go ;;
	a) exec bash "$DIR/agents.sh" ;;
	t) exec bash "$DIR/topics.sh" ;;
	p) exec bash "$DIR/open.sh" ;;
	d|x)
		[[ -n "$piece" ]] || exit 0
		action="done"
		[[ "$key" == d ]] || action=abandon
		exec bash "$DIR/finish.sh" "$action" "${root##*/}" "$piece" "$root"
		;;
esac
