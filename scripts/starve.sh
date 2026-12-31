#!/bin/sh
set -eu
[ $# -eq 1 ] || {
	echo "usage: [COUNT=20] [RUN=regexp] [CPUS=0] [PROCS=1] [RACE=1] [TIMEOUT=900] sh scripts/starve.sh ./package" >&2
	echo "Runs the package's tests COUNT times on the taskset list CPUS with GOMAXPROCS=PROCS, niced, so a test" >&2
	echo "that fails under host load fails here and the host is not loaded. Exit 1 when any test failed." >&2
	exit 2
}
pkg=$1
count=${COUNT:-20}
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
race=
[ "${RACE:-0}" = 0 ] || race=-race
dir=$(go list -f '{{.Dir}}' "$pkg")
nice -n 19 go test $race -c -o "$tmp/t.test" "$pkg"
cd "$dir"
rc=0
taskset -c "${CPUS:-0}" env GOMAXPROCS="${PROCS:-1}" nice -n 19 timeout "${TIMEOUT:-900}" \
	"$tmp/t.test" -test.v -test.count="$count" -test.run="${RUN:-.}" >"$tmp/out" 2>&1 || rc=$?
grep -E '^ *--- FAIL' "$tmp/out" | sed -E 's/^ *--- FAIL: ([^ ]+).*/\1/' | sort | uniq -c | sort -rn |
	while read -r n name; do echo "red $n of $count: $name"; done
grep -E '^ +[A-Za-z0-9_./-]+_test\.go:[0-9]+: ' "$tmp/out" | sort | uniq -c | sort -rn | head -20
[ "$rc" -eq 124 ] && echo "starve: timed out after ${TIMEOUT:-900}s"
[ "$rc" -eq 0 ] && echo "green $count of $count: $pkg cpus=${CPUS:-0} procs=${PROCS:-1}"
exit "$rc"
