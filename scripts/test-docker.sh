#!/bin/sh
set -eu
root=$(cd "$(dirname "$0")/.." && pwd)
if [ -z "${MOOR_DOCKER_NET:-}" ] && docker info --format '{{.SecurityOptions}}' | grep -q rootless; then
	run=${DOCKER_HOST#unix://}
	gw=$(docker network inspect bridge -f '{{(index .IPAM.Config 0).Gateway}}')
	export MOOR_DOCKER_NET=1 NO_PROXY="${NO_PROXY:+$NO_PROXY,}$gw" no_proxy="${no_proxy:+$no_proxy,}$gw"
	exec nsenter -n -t "$(cat "${run%/*}/docker.pid")" sh "$0"
fi
if [ -z "${MOOR_TEST_POSTGRES_DSN:-}" ]; then
	exec sh "$root/scripts/with-postgres.sh" sh "$0"
fi
log=$(mktemp "${TMPDIR:-/tmp}/moor-test-docker.XXXXXX")
status=0
trap 'if [ "$status" -eq 0 ]; then rm -f "$log"; fi' EXIT
cd "$root"
pkgs=${DOCKER_TEST_PKGS:?run this through make test-docker}
tags=${DOCKER_TEST_TAGS-browser}
race=-race
[ "${RACE:-1}" != 0 ] || race=
set --
if [ -n "${RUN:-}" ]; then set -- -run "$RUN"; fi
if [ -n "${SHARD:-}" ]; then
	if [ -n "${RUN:-}" ]; then echo "test-docker: SHARD and RUN do not combine" >&2; exit 2; fi
	# shellcheck disable=SC2086
	names=$(sh "$root/scripts/test-shard.sh" "$SHARD" -tags "$tags" $pkgs | paste -sd'|')
	if [ -z "$names" ]; then echo "test-docker: shard $SHARD holds no test" >&2; exit 1; fi
	set -- -run "^($names)$"
fi
# shellcheck disable=SC2086
MOOR_TEST_DOCKER=1 sh "$root/scripts/no-leftovers.sh" go test $race -count=1 -tags "$tags" -v -parallel "${MOOR_TEST_PARALLEL:-4}" -timeout 20m "$@" $pkgs >"$log" 2>&1 || status=$?
if [ "$status" -ne 0 ]; then
	sh "$root/scripts/fail-blocks.sh" "$log" >&2
	echo "test-docker: failed, the full log is $log" >&2
	exit "$status"
fi
grep -E '^(=== RUN|--- (FAIL|SKIP)|FAIL|ok|panic)|_test.go:[0-9]+:' "$log" | grep -v '^=== RUN' | tail -n 40 || true
if grep -q -- '--- SKIP' "$log"; then
	status=1
	echo "test-docker: a Docker test skipped, so it did not run against Docker; the full log is $log" >&2
	exit 1
fi
passed=$(grep -c -- '^--- PASS\|^    --- PASS' "$log" || true)
if [ "$passed" -eq 0 ]; then
	status=1
	echo "test-docker: no test ran; check RUN='${RUN:-}'; the full log is $log" >&2
	exit 1
fi
grep -E '^(    )?--- PASS' "$log" | sed -E 's/^ *--- PASS: (.*) \(([0-9.]+)s\)$/\2 \1/' | sort -rn | head -n 12 | sed 's/^/test-docker: slowest, seconds /' || true
grep -E '^ +phone_test.go:[0-9]+: ' "$log" | head -n 30 | sed 's/^ */test-docker: /' || true
echo "test-docker: $passed passed, 0 skipped"
