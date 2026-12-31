#!/bin/sh
set -eu
root=$(cd "$(dirname "$0")/.." && pwd)
if [ -z "${MOOR_TEST_POSTGRES_DSN:-}" ]; then
	exec sh "$root/scripts/with-postgres.sh" sh "$0"
fi
log=$(mktemp "${TMPDIR:-/tmp}/moor-test-store.XXXXXX")
status=0
names=
trap 'if [ "$status" -eq 0 ]; then rm -f "$log"; fi; if [ -n "$names" ]; then rm -f "$names"; fi' EXIT

cd "$root"
make --no-print-directory -s internal/web/static/app.css
pkgs=$(go list -f '{{if or .TestGoFiles .XTestGoFiles}}{{.ImportPath}}{{end}}' ./internal/adapter/store/... ./cmd/portal/...)
race=-race
[ "${RACE:-1}" != 0 ] || race=
set --
if [ -n "${STORE_SHARD:-}" ]; then
	names=$(mktemp "${TMPDIR:-/tmp}/moor-test-store-names.XXXXXX")
	# shellcheck disable=SC2086
	pattern=$(TEST_SLICE_LIST="$names" sh "$root/scripts/test-slice.sh" "$STORE_SHARD" $pkgs) || { status=$?; exit "$status"; }
	set -- -run "$pattern"
fi
# shellcheck disable=SC2086
sh "$root/scripts/no-leftovers.sh" go test $race -count=1 -v "$@" $pkgs >"$log" 2>&1 || status=$?
if [ "$status" -ne 0 ]; then
	sh "$root/scripts/fail-blocks.sh" "$log" >&2
	echo "test-store: failed, the full log is $log" >&2
	exit "$status"
fi
grep -E '^(=== RUN|--- (FAIL|SKIP)|FAIL|ok|panic)|_test.go:[0-9]+:' "$log" | grep -v '^=== RUN' | tail -n 40 || true
if grep -q -- '--- SKIP' "$log"; then
	status=1
	echo "test-store: a store test skipped, so it did not run against Postgres" >&2
	exit 1
fi
if [ -n "$names" ]; then
	grep '^Test' "$names" | sort -u >"$names.want"
	sed -n 's/^--- PASS: \([^ ]*\) .*/\1/p' "$log" | sort -u >"$names.ran"
	missing=$(comm -23 "$names.want" "$names.ran")
	rm -f "$names.want" "$names.ran"
	if [ -n "$missing" ]; then
		status=1
		echo "test-store: shard $STORE_SHARD did not run these of its tests:" >&2
		echo "$missing" >&2
		exit 1
	fi
fi
echo "test-store: $(grep -c -- '^--- PASS\|^    --- PASS' "$log") passed, 0 skipped${STORE_SHARD:+, shard $STORE_SHARD}"
