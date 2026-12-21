#!/bin/sh
set -u
mark="$$.$(date +%s)"
trap : INT TERM HUP
status=0
MOOR_RUN=$mark "$@" || status=$?
left=$(grep -lsxzF "MOOR_RUN=$mark" /proc/[0-9]*/environ | cut -d/ -f3)
if [ -n "$left" ]; then
	echo "no-leftovers: killing what the run left running:" >&2
	# shellcheck disable=SC2086
	ps -o pid=,args= -p "$(echo $left | tr ' ' ,)" >&2
	# shellcheck disable=SC2086
	kill -KILL $left 2>/dev/null
fi
exit "$status"
