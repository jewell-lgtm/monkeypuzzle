#!/usr/bin/env bash
# Herdr binds one key after the prefix. This popup reads the next key.
set -eu
DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
printf 't  Topics\np  Pieces (Enter)\nEsc  Cancel\n'
while IFS= read -rsn1 key; do
	case "$key" in
		t) exec bash "$DIR/topics.sh" ;;
		p|'') exec bash "$DIR/open.sh" ;;
		$'\e'|q) exit 0 ;;
	esac
done
