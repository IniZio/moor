#!/bin/sh
# Drives whole-guard.sh and the Makefile targets it guards: an agent is refused at once with two lines, WHOLE with a reason lets it through, a person and GitHub are never refused, a narrowing variable passes, and every whole-suite target runs the guard before anything else.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/.." && pwd)
guard=$here/whole-guard.sh
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
fail=0
check() {
	name=$1
	shift
	if "$@"; then echo "ok   whole-guard: $name"; else echo "FAIL whole-guard: $name"; fail=1; fi
}
clean() { env -i PATH="$PATH" HOME="${HOME:-/}" "$@"; }
exits() {
	want=$1
	shift
	rc=0
	"$@" >"$dir/out" 2>"$dir/err" || rc=$?
	[ "$rc" = "$want" ]
}
two_lines() { [ "$(wc -l <"$dir/err" | tr -d ' ')" = 2 ] && sed -n 1p "$dir/err" | grep -q '^refused: ' && sed -n 2p "$dir/err" | grep -q '^instead: '; }
says() { grep -qF -- "$1" "$dir/err"; }

targets="test test-no-portal test-store test-docker check ci ci-unit ci-store test-map"
for t in $targets; do
	check "$t is refused to an agent with exit 2" exits 2 clean CLAUDECODE=1 sh "$guard" "$t"
	check "$t is refused in two lines, what and what to run instead" two_lines
	check "$t names the narrow command" says "make test-"
	check "$t is allowed to a person at a terminal" exits 0 clean sh "$guard" "$t"
	check "$t is allowed under GitHub Actions even when an agent variable is set" exits 0 clean GITHUB_ACTIONS=true CLAUDECODE=1 sh "$guard" "$t"
	check "$t is allowed with a WHOLE reason" exits 0 clean CLAUDECODE=1 WHOLE='release check before the tag' sh "$guard" "$t"
	check "$t prints the WHOLE reason" says "WHOLE: release check before the tag"
	check "$t is allowed when another make started it" exits 0 clean CLAUDECODE=1 sh "$guard" --nested "$t"
done
for v in CLAUDECODE CODEX_SANDBOX CODEX_SANDBOX_NETWORK_DISABLED CURSOR_AGENT MOOR_AGENT; do
	check "$v marks an agent" exits 2 clean "$v=1" sh "$guard" test
done
check "an empty agent variable is not an agent" exits 0 clean CLAUDECODE= sh "$guard" test
check "an empty WHOLE is refused" exits 2 clean CLAUDECODE=1 WHOLE= sh "$guard" ci
check "a one-word WHOLE is refused" exits 2 clean CLAUDECODE=1 WHOLE=please sh "$guard" ci
check "a one-word WHOLE is named in the refusal" says "WHOLE='please' is not a reason in words"
check "a one-word WHOLE still gets two lines" two_lines
check "a blank WHOLE is refused" exits 2 clean CLAUDECODE=1 WHOLE='   ' sh "$guard" ci
check "make test-docker with RUN is allowed" exits 0 clean CLAUDECODE=1 sh "$guard" test-docker TestBoxStart
check "make test-docker with SHARD is allowed" exits 0 clean CLAUDECODE=1 sh "$guard" test-docker 1/5
check "make test-map with MAP_PKGS is allowed" exits 0 clean CLAUDECODE=1 sh "$guard" test-map ./cmd/portal
check "make test-map with an empty MAP_PKGS is refused" exits 2 clean CLAUDECODE=1 sh "$guard" test-map ''
check "make test-docker with an empty RUN is refused" exits 2 clean CLAUDECODE=1 sh "$guard" test-docker ''
check "make test-no-portal with UNIT_PART is allowed" exits 0 clean CLAUDECODE=1 sh "$guard" test-no-portal light
check "make test-store with STORE_SHARD is allowed" exits 0 clean CLAUDECODE=1 sh "$guard" test-store 2/4
check "make ci-unit with UNIT_PART is allowed" exits 0 clean CLAUDECODE=1 sh "$guard" ci-unit heavy
check "make ci-store with STORE_SHARD is allowed" exits 0 clean CLAUDECODE=1 sh "$guard" ci-store 1/4

for t in $targets; do
	check "make $t runs the guard first and refuses an agent" exits 2 clean CLAUDECODE=1 timeout 60 make -C "$root" --no-print-directory "$t"
	check "make $t says why it refused" says "refused: make $t would run"
done
check "make takes the narrowing variable: test-docker RUN" exits 0 clean CLAUDECODE=1 make -C "$root" --no-print-directory guard-test-docker RUN=TestA
check "make takes the narrowing variable: test-docker SHARD" exits 0 clean CLAUDECODE=1 make -C "$root" --no-print-directory guard-test-docker SHARD=1/5
check "make takes the narrowing variable: test-map MAP_PKGS" exits 0 clean CLAUDECODE=1 make -C "$root" --no-print-directory guard-test-map MAP_PKGS=./cmd/portal
check "make test-map without MAP_PKGS is refused" exits 2 clean CLAUDECODE=1 make -C "$root" --no-print-directory guard-test-map
check "make takes the narrowing variable: test-no-portal UNIT_PART" exits 0 clean CLAUDECODE=1 make -C "$root" --no-print-directory guard-test-no-portal UNIT_PART=light
check "make takes the narrowing variable: test-store STORE_SHARD" exits 0 clean CLAUDECODE=1 make -C "$root" --no-print-directory guard-test-store STORE_SHARD=1/4
check "make takes WHOLE as a variable" exits 0 clean CLAUDECODE=1 make -C "$root" --no-print-directory guard-ci WHOLE='a full gate before release'
check "make passes a WHOLE from the environment" exits 0 clean CLAUDECODE=1 WHOLE='a full gate before release' make -C "$root" --no-print-directory guard-ci
check "a make started by make is not refused again" exits 0 clean CLAUDECODE=1 MAKELEVEL=1 make -C "$root" --no-print-directory guard-ci
check "the guard is no default goal" test "$(clean make -C "$root" --no-print-directory -s -f Makefile -f - which <<'EOF'
which:
	@echo $(.DEFAULT_GOAL)
EOF
)" = setup
exit "$fail"
