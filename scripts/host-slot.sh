#!/bin/sh
set -eu
[ $# -gt 0 ] || { echo "usage: host-slot.sh command [args...]" >&2; exit 2; }
lock=${MOOR_DOCKER_SLOT:-/tmp/moor-docker-test-slot.lock}
if [ "${MOOR_HOST_SLOT:-}" = "$lock" ] && [ "$(stat -Lc %d:%i /proc/self/fd/9 2>/dev/null)" = "$(stat -Lc %d:%i "$lock")" ]; then
	exec "$@"
fi
[ -e "$lock" ] || (umask 000 && : >>"$lock")
exec 9<"$lock"
if ! flock -n 9; then
	echo "test-docker: waiting for the Docker test slot, held by $(cat "$lock" 2>/dev/null || true)" >&2
	flock 9
fi
printf 'worktree %s pid %s\n' "$(pwd)" "$$" | dd of="$lock" conv=nocreat status=none
MOOR_HOST_SLOT=$lock
export MOOR_HOST_SLOT
exec "$@"
