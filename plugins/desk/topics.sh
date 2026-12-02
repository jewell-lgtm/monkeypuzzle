#!/usr/bin/env bash
set -euo pipefail
mp="${MP_BIN:-mp}"
for tool in jq fzf; do
	command -v "$tool" >/dev/null || { echo "mp topics requires $tool" >&2; exit 1; }
done

# Escape returns to the topic list. A member is addressed by its stable ID.
members() {
	local view rows selection id rc
	view="$("$mp" desk topic show "$1" --json)"
	rows="$(jq -r '.members[] | [
		((.project // "?") + "/" + (.piece // .piece_id) +
		 (if .box then "@" + .box else "" end)),
		(.status // .outcome), (if .outcome == "active" then .piece_id else "" end),
		(.box // ""), (.status_line // .outcome)
	] | @tsv' <<<"$view")"
	MP_TOPIC_BRIEF="$(jq -r '[.brief, .plan // empty] | join("\n\n")' <<<"$view")"
	export MP_TOPIC_BRIEF
	if [[ -z "$rows" ]]; then rows=$'(no member pieces)\t\t\t\t'; fi
	rc=0
	# The fzf preview shell reads the exported brief.
	# shellcheck disable=SC2016
	selection="$(fzf --delimiter=$'\t' --with-nth=1,2 --prompt="$1> " \
		--header='Enter jump · Esc back' \
		--preview='printf "%s\n\n%s\n" "$MP_TOPIC_BRIEF" {5}' \
		--preview-window='down,35%,wrap' <<<"$rows")" || rc=$?
	case "$rc" in 1|130) return 0 ;; 0) ;; *) return "$rc" ;; esac
	id="$(cut -f3 <<<"$selection")"
	[[ -n "$id" ]] || return 0
	if [[ -n "$(cut -f4 <<<"$selection")" ]]; then
		printf '%s is on another host. Press Enter to return.\n' "$(cut -f1 <<<"$selection")"
		read -r _ || true
		return 0
	fi
	exec "$mp" desk go "$id"
}

state=open
while :; do
	if [[ "$state" == open ]]; then
		data="$("$mp" desk topic list --json)"
		action=close
		other=closed
	else
		data="$("$mp" desk topic list --closed --json)"
		action=reopen
		other=open
	fi
	rows="$(jq -r '.[] | [.id, (.brief | gsub("[[:space:]]+"; " "))] | @tsv' <<<"$data")"
	if [[ -z "$rows" ]]; then rows=$'\tNo '"$state topics"; fi
	rc=0
	out="$(fzf --delimiter=$'\t' --with-nth=1,2 --expect=ctrl-d,ctrl-o \
		--prompt="$state topics> " --header="Enter members · ^D $action · ^O $other" \
		--preview='printf "%s\n" {2}' --preview-window='down,35%,wrap' <<<"$rows")" || rc=$?
	case "$rc" in 0|1) ;; 130) exit 0 ;; *) exit "$rc" ;; esac
	key="$(sed -n '1p' <<<"$out")"
	id="$(sed -n '2p' <<<"$out" | cut -f1)"
	if [[ "$key" == ctrl-o ]]; then state="$other"; continue; fi
	if [[ -z "$id" ]]; then continue; fi
	if [[ "$key" == ctrl-d ]]; then
		"$mp" desk topic "$action" "$id" >/dev/null
	else
		members "$id"
	fi
done
