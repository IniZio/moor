#!/bin/sh
set -eu
[ $# -gt 0 ] || { echo "usage: host-slot.sh command [args...]" >&2; exit 2; }
lock=${MOOR_DOCKER_SLOT:-/tmp/moor-docker-test-slot.lock}
[ -e "$lock" ] || (umask 000 && : >>"$lock")
exec 9<"$lock"
if ! flock -n 9; then
	echo "test-docker: waiting for the Docker test slot, held by $(cat "$lock" 2>/dev/null || true)" >&2
	flock 9
fi
# The lock file doubles as the holder's note: only the holder writes it, and only after it holds the lock.
printf 'worktree %s pid %s\n' "$(pwd)" "$$" | dd of="$lock" conv=nocreat status=none
exec "$@"
