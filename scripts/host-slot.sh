#!/bin/sh
set -eu
[ $# -gt 0 ] || { echo "usage: host-slot.sh [--held] command [args...]" >&2; exit 2; }
dir=${MOOR_SLOT_DIR:-/tmp/moor-test-slots}
mine=
case "${MOOR_HOST_SLOT:-}" in "$dir"/*)
	mine=$(stat -Lc %d:%i /proc/self/fd/9 2>/dev/null || true)
	[ "$mine" = "$(stat -Lc %d:%i "$MOOR_HOST_SLOT" 2>/dev/null || echo none)" ] || mine=
	;;
esac
if [ "$1" = "--held" ]; then
	[ -n "$mine" ]
	exit
fi
# Development yields to the live service's tasks: slotted commands run at the lowest priority. MOOR_HOST_NICE=0 turns it off.
run() {
	if [ "${MOOR_HOST_NICE:-1}" != 0 ] && command -v nice >/dev/null 2>&1; then exec nice -n 19 "$@"; fi
	exec "$@"
}
# Without flock (a Mac without util-linux) the slots do not exist and the command runs at once.
if [ -n "$mine" ] || ! command -v flock >/dev/null 2>&1; then
	run "$@"
fi
n=${MOOR_HOST_SLOTS:-2}
label=$(printf %s "$*" | tr '\n' ' ' | cut -c1-70)
[ -d "$dir" ] || (umask 000 && mkdir -p "$dir")
start=$(date +%s)
announced=
while :; do
	i=1
	while [ "$i" -le "$n" ]; do
		slot=$dir/slot-$i
		[ -e "$slot" ] || (umask 000 && : >>"$slot")
		exec 9<"$slot"
		if flock -n 9; then break 2; fi
		i=$((i + 1))
	done
	if [ -z "$announced" ]; then
		holders=$(for k in $(seq 1 "$n"); do cat "$dir/slot-$k" 2>/dev/null; done | tr '\n' ';')
		echo "host-slot: waiting for a free slot of $n since $(date +%T), held by: ${holders%;}. Waiting to run: $label" >&2
		announced=1
	fi
	sleep 1
done
echo "host-slot: got slot $i of $n, waited $(($(date +%s) - start)) s. Running: $label" >&2
printf 'worktree %s pid %s\n' "$(pwd)" "$$" | dd of="$slot" conv=nocreat status=none
MOOR_HOST_SLOT=$slot
export MOOR_HOST_SLOT
run "$@"
