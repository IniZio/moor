#!/bin/sh
# Drives host-slot.sh with stub commands: runs queue behind the holder and name it, a nested call under the slot passes through, a stale marker does not, and a SIGKILLed holder frees the slot.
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

ready_within() { timeout 8 sh -c "read -r _ <\"\$1\"" sh "$dir/ready"; }
cat >"$dir/holder.sh" <<'EOF'
timeout 2 sh "$HS" sh -c 'echo nested >>"$1"' sh "$ORDER" || echo nested-failed >>"$ORDER"
echo >"$READY"
sleep 2
echo holder-end >>"$ORDER"
EOF
HS=$here/host-slot.sh ORDER=$dir/nested-order READY=$dir/ready sh "$here/host-slot.sh" sh "$dir/holder.sh" &
first=$!
ready_within || fail=1
sh "$here/host-slot.sh" sh -c 'echo second >>"$1"' sh "$dir/nested-order" 2>"$dir/nested-err"
wait "$first"
check "a nested call under a held slot does not wait" test "$(tr '\n' ' ' <"$dir/nested-order")" = "nested holder-end second "
check "a top-level run still queues after a nested call and names the holder" grep -q "held by worktree $(pwd) pid $first\$" "$dir/nested-err"

env -u MOOR_HOST_SLOT sh "$here/host-slot.sh" printenv MOOR_HOST_SLOT >"$dir/marker"
check "the holder exports the lock it holds" test "$(cat "$dir/marker")" = "$MOOR_DOCKER_SLOT"

cat >"$dir/stale-holder.sh" <<'EOF'
echo holder-start >>"$ORDER"
echo >"$READY"
sleep 2
echo holder-end >>"$ORDER"
EOF
ORDER=$dir/stale-order READY=$dir/ready sh "$here/host-slot.sh" sh "$dir/stale-holder.sh" &
first=$!
ready_within || fail=1
MOOR_HOST_SLOT=$MOOR_DOCKER_SLOT sh "$here/host-slot.sh" sh -c 'echo stale-start >>"$1"' sh "$dir/stale-order" 2>"$dir/stale-err"
wait "$first"
check "a stale marker without the lock held does not skip the wait" test "$(tr '\n' ' ' <"$dir/stale-order")" = "holder-start holder-end stale-start "
check "a stale marker run names the holder it waited for" grep -q "held by worktree $(pwd) pid $first\$" "$dir/stale-err"

sh "$here/host-slot.sh" sh -c 'exec sh "$1" sh -c "echo >\"\$1\"; exec sleep 60" sh "$2"' sh "$here/host-slot.sh" "$dir/ready" &
holder=$!
ready_within || fail=1
kill -9 "$holder"
wait "$holder" 2>/dev/null || true
check "a SIGKILLed holder that made a nested call frees the slot" timeout 5 sh "$here/host-slot.sh" true
exit "$fail"
