#!/bin/sh
# Drives host-slot.sh with stub commands: runs queue behind the holders and name them, at most MOOR_HOST_SLOTS run at once, a nested call under a slot passes through, a stale marker does not, a SIGKILLed holder frees its slot, the command runs at the lowest priority unless MOOR_HOST_NICE=0 (HOST_ names work alongside, default queue /tmp/host-slots), and it and make pass -trimpath to go once.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
MOOR_SLOT_DIR=$dir/slots
MOOR_HOST_SLOTS=1
export MOOR_SLOT_DIR MOOR_HOST_SLOTS
unset MOOR_HOST_NICE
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
check "second run says it waits and names the holder" grep -q "waiting for a free slot of 1 since .*, held by: worktree $(pwd) pid $first\. " "$dir/err"
check "second run says how long it waited" grep -q "got slot 1 of 1, waited [1-9][0-9]* s" "$dir/err"

sh "$here/host-slot.sh" sh -c 'echo >"$1"; exec sleep 60' sh "$dir/ready" &
holder=$!
read -r _ <"$dir/ready"
kill -9 "$holder"
wait "$holder" 2>/dev/null || true
check "a SIGKILLed holder frees the slot" timeout 5 sh "$here/host-slot.sh" true

ready_within() { timeout 8 sh -c "read -r _ <\"\$1\"" sh "$dir/ready"; }
cat >"$dir/holder.sh" <<'EOF'
timeout 10 sh "$HS" sh -c 'echo nested >>"$1"' sh "$ORDER" || echo nested-failed >>"$ORDER"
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
check "a top-level run still queues after a nested call and names the holder" grep -q ", held by: worktree $(pwd) pid $first\. " "$dir/nested-err"

env -u MOOR_HOST_SLOT sh "$here/host-slot.sh" printenv MOOR_HOST_SLOT >"$dir/marker"
cat >"$dir/names.sh" <<'EOF'
echo "$HOST_SLOT $MOOR_HOST_SLOT"
EOF
cat >"$dir/default.sh" <<'EOF'
env -u MOOR_SLOT_DIR -u HOST_SLOT_DIR -u HOST_SLOT -u MOOR_HOST_SLOT MOOR_HOST_SLOTS=50 sh "$1" printenv HOST_SLOT
EOF
cat >"$dir/hostnested.sh" <<'EOF'
export HOST_SLOT_DIR=$1 HOST_SLOTS=1
unset MOOR_HOST_SLOT MOOR_SLOT_DIR
sh "$2" sh -c 'unset MOOR_HOST_SLOT; timeout 3 sh "$1" true' sh "$2"
EOF
check "the holder exports the lock it holds to both name families" test "$(env -u MOOR_HOST_SLOT -u HOST_SLOT sh "$here/host-slot.sh" sh "$dir/names.sh")" = "$MOOR_SLOT_DIR/slot-1 $MOOR_SLOT_DIR/slot-1"
case "$(sh "$dir/default.sh" "$here/host-slot.sh")" in /tmp/host-slots/slot-*) ok=0 ;; *) ok=1 ;; esac
check "with no directory set the queue is the host-wide /tmp/host-slots" test "$ok" = 0
check "a slot held under the HOST_ names passes a nested call through" sh "$dir/hostnested.sh" "$dir/hostslots" "$here/host-slot.sh"
check "the holder exports the lock it holds" test "$(cat "$dir/marker")" = "$MOOR_SLOT_DIR/slot-1"

cat >"$dir/stale-holder.sh" <<'EOF'
echo holder-start >>"$ORDER"
echo >"$READY"
sleep 2
echo holder-end >>"$ORDER"
EOF
ORDER=$dir/stale-order READY=$dir/ready sh "$here/host-slot.sh" sh "$dir/stale-holder.sh" &
first=$!
ready_within || fail=1
MOOR_HOST_SLOT=$MOOR_SLOT_DIR/slot-1 sh "$here/host-slot.sh" sh -c 'echo stale-start >>"$1"' sh "$dir/stale-order" 2>"$dir/stale-err"
wait "$first"
check "a stale marker without the lock held does not skip the wait" test "$(tr '\n' ' ' <"$dir/stale-order")" = "holder-start holder-end stale-start "
check "a stale marker run names the holder it waited for" grep -q ", held by: worktree $(pwd) pid $first\. " "$dir/stale-err"

sh "$here/host-slot.sh" sh -c 'exec sh "$1" sh -c "echo >\"\$1\"; exec sleep 60" sh "$2"' sh "$here/host-slot.sh" "$dir/ready" &
holder=$!
ready_within || fail=1
kill -9 "$holder"
wait "$holder" 2>/dev/null || true
check "a SIGKILLed holder that made a nested call frees the slot" timeout 5 sh "$here/host-slot.sh" true

cat >"$dir/job.sh" <<'EOF'
echo start >>"$LOG"
sleep 1
echo end >>"$LOG"
EOF
for _ in 1 2 3 4 5; do LOG=$dir/jobs MOOR_HOST_SLOTS=2 sh "$here/host-slot.sh" sh "$dir/job.sh" 2>/dev/null & done
wait
peak=$(awk '/start/ { run++ } /end/ { run-- } run > max { max = run } END { print max }' "$dir/jobs")
check "five runs on two slots run all five, two at a time" test "$(grep -c end "$dir/jobs")" = 5 -a "$peak" = 2

MOOR_HOST_SLOTS=2 sh "$here/host-slot.sh" sh -c 'echo >"$1"; exec sleep 60' sh "$dir/ready" &
holder=$!
ready_within || fail=1
check "a second slot is free while the first is held" timeout 5 env MOOR_HOST_SLOTS=2 sh "$here/host-slot.sh" true
kill -9 "$holder"
wait "$holder" 2>/dev/null || true
check "a process outside any slot is not held" test "$(env -u MOOR_HOST_SLOT sh "$here/host-slot.sh" --held && echo held || echo free)" = free
check "a process under a slot is held" sh "$here/host-slot.sh" sh "$here/host-slot.sh" --held
mkdir "$dir/bin"
cat >"$dir/bin/nice" <<'EOF'
#!/bin/sh
echo "$*" >>"$NICELOG"
shift 2
exec "$@"
EOF
chmod +x "$dir/bin/nice"
nice_log() { : >"$dir/nice.log"; env PATH="$dir/bin:$PATH" NICELOG="$dir/nice.log" "$@" sh "$here/host-slot.sh" true; cat "$dir/nice.log"; }
check "a slotted command is started through nice -n 19" test "$(nice_log)" = "-n 19 true"
check "MOOR_HOST_NICE=0 starts it without nice" test -z "$(nice_log MOOR_HOST_NICE=0)"
check "a slotted command runs at nice 19" test "$(sh "$here/host-slot.sh" nice)" = 19
goflags() { env "$@" sh "$here/host-slot.sh" printenv GOFLAGS; }
check "a slotted command builds with -trimpath so worktrees share their compiled packages" test "$(goflags -u GOFLAGS)" = -trimpath
check "a slotted command adds -trimpath after the flags already set" test "$(goflags GOFLAGS=-mod=mod)" = "-mod=mod -trimpath"
check "a slotted command names -trimpath once" test "$(goflags GOFLAGS='-mod=mod -trimpath')" = "-mod=mod -trimpath"
make_goflags() { printf 'show:\n\t@printf %%s "$$GOFLAGS"\n' | env "$@" make --no-print-directory -s -C "$here/.." -f Makefile -f - show; }
check "make passes -trimpath to every go command" test "$(make_goflags -u GOFLAGS)" = -trimpath
check "make adds -trimpath after the flags already set, once" test "$(make_goflags GOFLAGS=-mod=mod)" = "-mod=mod -trimpath" -a "$(make_goflags GOFLAGS='-mod=mod -trimpath')" = "-mod=mod -trimpath"
make_held() { printf 'probe:\n\t@$(IN_SLOT) -f Makefile -f "%s" probe-held\nprobe-held:\n\t@sh scripts/host-slot.sh --held && echo held || echo free\n' "$dir/probe.mk" >"$dir/probe.mk"; env -u HOST_SLOT -u MOOR_HOST_SLOT make --no-print-directory -s -C "$here/.." -f Makefile -f "$dir/probe.mk" probe 2>/dev/null; }
check "a step that make runs under its slot is held" test "$(make_held)" = held
exit "$fail"
