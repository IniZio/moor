#!/bin/sh
set -eu
root=$(cd "$(dirname "$0")/.." && pwd)
cd "$root"
make --no-print-directory -s internal/web/static/app.css
if [ -z "${MOOR_TEST_POSTGRES_DSN:-}" ]; then
	if dsn=$(sh "$root/scripts/quick-postgres.sh"); then
		MOOR_TEST_POSTGRES_DSN=$dsn
		export MOOR_TEST_POSTGRES_DSN
	else
		echo "test-quick: no Postgres, so the store and portal tests skip" >&2
	fi
fi
pkgs=$(go list "$@")
builds=$(printf '%s\n' "$pkgs" | grep -E '/e2e$|/internal/adapter/docker$' || true)
cached=$(printf '%s\n' "$pkgs" | grep -vE '/e2e$|/internal/adapter/docker$' || true)
out=$(mktemp "${TMPDIR:-/tmp}/moor-test-quick.XXXXXX")
trap 'rm -f "$out"' EXIT
status=0
# shellcheck disable=SC2086
[ -z "$cached" ] || go test $cached >"$out" 2>&1 &
pid=$!
# shellcheck disable=SC2086
[ -z "$builds" ] || go test -count=1 $builds || status=$?
wait "$pid" || status=$?
cat "$out"
exit "$status"
