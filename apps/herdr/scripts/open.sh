#!/usr/bin/env bash
# Open flow: pick a piece (or a project's main workspace) across all
# registered projects and hand off to `mp switch`, which performs the herdr
# workspace focus/create. herdr's own switcher only shows workspaces that are
# already live; this picker reaches every piece mp knows about — including
# ones with a worktree but no workspace yet — with a git preview. A name
# that matches nothing (or ctrl-o) creates the piece instead, and ctrl-d /
# ctrl-x end a piece's life through finish.sh.
#
# The startup refresh runs in the background. Once the fresh snapshot is
# saved, fzf reloads it and tracks the highlighted piece across that reload
# only. Typing a filter afterwards moves the cursor as fzf normally does.

DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=./helpers.sh
source "$DIR/helpers.sh"

# build_rows reads `mp go --pieces-only` on stdin and writes TAB-separated fzf rows:
#   <display>\t<project>\t<piece>\t<worktree>\t<project-path>
# One "(main)" row per existing project, then one row per piece. Only the
# <display> column is shown by fzf; <project> plus <piece> drive the mp
# switch call, <worktree> feeds the preview, and <project-path> is the repo
# the lifecycle keys run mp in. A piece checked out on a branch that differs
# from its name shows the branch in its label.
# Branch adoption lives in adopt.sh, not here.
build_rows() {
	jq -r '
		.projects[]
		| select(.exists and .is_project)
		| .name as $proj
		| .path as $path
		| ( [ { label: "(main)", piece: "", worktree: $path } ]
		    + ( (.pieces // []) | map({
		          label: (if (.branch // "") != "" and .branch != .name then .name + "  [" + .branch + "]" else .name end),
		          piece: .name, worktree: .worktree_path
		        }) ) )
		| .[]
		| [ ($proj + "/" + .label), $proj, .piece, .worktree, $path ]
		| @tsv
	'
}

rows() {
	local go_json
	# Keep the previous rows if the fresh query fails.
	go_json="$("$(mp_bin)" go --pieces-only)" || go_json="$("$(mp_bin)" go --pieces-only --cached)"
	build_rows <<<"$go_json"
}

# fzf 0.73 fixed background transforms that emit a reload action.
supports_background_reload() {
	local version
	version="$(fzf --version)"
	[[ "$version" =~ ^([0-9]+)\.([0-9]+) ]] && (( BASH_REMATCH[1] > 0 || BASH_REMATCH[2] >= 73 ))
}

main() {
	set -euo pipefail
	case "${1:-}" in
		rows) rows; return ;;
		cached-rows) "$(mp_bin)" go --pieces-only --cached | build_rows; return ;;
		refresh)
			if "$(mp_bin)" go --pieces-only >/dev/null; then
				printf 'transform(bash "%s/open.sh" reload-saved)\n' "$DIR"
			fi
			return
			;;
		reload-saved)
			# track-current with no match under the cursor would turn on
			# global tracking, which untrack-current cannot turn off.
			if (( ${FZF_MATCH_COUNT:-0} > 0 )); then
				printf 'track-current+'
			fi
			printf 'reload-sync(bash "%s/open.sh" cached-rows)\n' "$DIR"
			return
			;;
	esac
	ensure_env

	# The fzf key bindings re-invoke mp and finish.sh from a plain sh, so the
	# binary override must travel through the environment.
	MP_PLUGIN_BIN="$(mp_bin)"
	export MP_PLUGIN_BIN
	local go_json latest_json rows projects reload out rc=0 query key selection proj piece
	local startup=()
	reload="bash \"$DIR/open.sh\" rows"
	if [[ -z "${MP_PLUGIN_FILTER+x}" ]] && supports_background_reload &&
		go_json="$("$MP_PLUGIN_BIN" go --pieces-only --cached 2>/dev/null)"; then
		# Read the saved rows before the start event. Query in the background
		# so tracking blocks input only for the reload of the saved snapshot.
		# shellcheck disable=SC2054 # --id-nth takes a comma-separated field list
		startup=(--sync --id-nth=2,3 --bind "start:bg-transform(bash \"$DIR/open.sh\" refresh)" --bind "load:untrack-current")
	else
		go_json="$("$MP_PLUGIN_BIN" go --pieces-only)"
	fi
	rows="$(build_rows <<<"$go_json")"
	if [[ -z "$rows" && "${#startup[@]}" -eq 0 ]]; then
		die "no pieces or projects found"
	fi
	out="$(printf '%s' "$rows" | fzf_pick_or_create \
		${startup[@]+"${startup[@]}"} \
		--with-nth=1 \
		--prompt='piece> ' \
		--header='enter open · ^O create what you typed · ^D done · ^X abandon' \
		--bind "ctrl-d:bg-cancel+execute(bash \"$DIR/finish.sh\" done {2} {3} {5})+reload-sync($reload)" \
		--bind "ctrl-x:bg-cancel+execute(bash \"$DIR/finish.sh\" abandon {2} {3} {5})+reload-sync($reload)" \
		--preview='git -C {4} -c color.ui=always status -sb 2>/dev/null; echo; git -C {4} log --oneline -5 2>/dev/null' \
		--preview-window='right,50%')" || rc=$?
	# 1 is "typed a name that matches nothing" — a create, not a failure.
	[[ "$rc" -eq 0 || "$rc" -eq 1 ]] || picker_exit "$rc"

	query="$(sed -n 1p <<<"$out")"
	key="$(sed -n 2p <<<"$out")"
	selection="$(sed -n 3p <<<"$out")"

	# The lifecycle keys never reach here under fzf — they act and reload
	# inside the picker — but the non-interactive seam replays them so the
	# wiring is testable.
	case "$key" in
		ctrl-d) exec bash "$DIR/finish.sh" "done" "$(cut -f2 <<<"$selection")" "$(cut -f3 <<<"$selection")" "$(cut -f5 <<<"$selection")" ;;
		ctrl-x) exec bash "$DIR/finish.sh" abandon "$(cut -f2 <<<"$selection")" "$(cut -f3 <<<"$selection")" "$(cut -f5 <<<"$selection")" ;;
	esac

	# A create key, or Enter with nothing matched: mint what was typed.
	if [[ -n "$key" || -z "$selection" ]]; then
		# Include projects discovered during the reload when resolving a
		# qualified create query. The original snapshot also works on cold starts.
		latest_json="$("$MP_PLUGIN_BIN" go --pieces-only --cached 2>/dev/null)" || latest_json="$go_json"
		projects="$(build_project_rows <<<"$latest_json")"
		create_from_query "$query" "$projects"
	fi

	proj="$(cut -f2 <<<"$selection")"
	piece="$(cut -f3 <<<"$selection")"

	if [[ -n "$piece" ]]; then
		exec "$(mp_bin)" switch --project "$proj" --piece "$piece"
	fi
	exec "$(mp_bin)" switch --project "$proj"
}

# Run main only when executed directly, so the test runner can source this
# file and call build_rows in isolation.
if [[ "${BASH_SOURCE[0]}" == "${0}" ]]; then
	main "$@"
fi
