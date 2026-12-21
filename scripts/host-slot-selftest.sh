#!/bin/sh
# Drives host-slot.sh with stub commands: a second run queues behind the first, names it, and a SIGKILLed holder frees the slot.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
MOOR_DOCKER_SLOT=$dir/slot
export MOOR_DOCKER_SLOT
mkfifo "$dir/ready"
fail=0
check() {
	name=$1
	shift
	if "$@"; then echo "ok   host-slot: $name"; else echo "FAIL host-slot: $name"; fail=1; fi
}

sh "$here/host-slot.sh" sh -c 'echo first-start >>"$1"; echo >"$2"; sleep 2; echo first-end >>"$1"' sh "$dir/order" "$dir/ready" &
first=$!
read -r _ <"$dir/ready"
sh "$here/host-slot.sh" sh -c 'echo second-start >>"$1"' sh "$dir/order" 2>"$dir/err"
wait "$first"
check "second run starts after the first ends" test "$(tr '\n' ' ' <"$dir/order")" = "first-start first-end second-start "
check "second run says it waits and names the holder" grep -q "waiting for the Docker test slot, held by worktree $(pwd) pid $first\$" "$dir/err"

sh "$here/host-slot.sh" sh -c 'echo >"$1"; exec sleep 60' sh "$dir/ready" &
holder=$!
read -r _ <"$dir/ready"
kill -9 "$holder"
wait "$holder" 2>/dev/null || true
check "a SIGKILLed holder frees the slot" timeout 5 sh "$here/host-slot.sh" true
exit "$fail"
