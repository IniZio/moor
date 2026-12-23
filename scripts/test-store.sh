#!/bin/sh
set -eu
root=$(cd "$(dirname "$0")/.." && pwd)
if [ -z "${MOOR_TEST_POSTGRES_DSN:-}" ]; then
	exec sh "$root/scripts/with-postgres.sh" sh "$0"
fi
log=$(mktemp "${TMPDIR:-/tmp}/moor-test-store.XXXXXX")
status=0
trap 'if [ "$status" -eq 0 ]; then rm -f "$log"; fi' EXIT

cd "$root"
make --no-print-directory -s internal/web/static/app.css
sh "$root/scripts/no-leftovers.sh" go test -race -count=1 -v ./internal/adapter/store/... ./cmd/portal/... >"$log" 2>&1 || status=$?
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
echo "test-store: $(grep -c -- '^--- PASS\|^    --- PASS' "$log") passed, 0 skipped"
