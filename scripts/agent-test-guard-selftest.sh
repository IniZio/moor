#!/bin/sh
# Drives agent-test-guard.sh with command lines that run a whole suite, which it refuses with exit 2 and two lines on stderr, and command lines that run what a change needs, which it lets through, as an argument, on stdin and as the JSON of a PreToolUse hook.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
guard=$here/agent-test-guard.sh
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
fail=0
total=0
check() {
	total=$((total + 1))
	if "$@"; then echo "ok   agent-test-guard: $name"; else
		echo "FAIL agent-test-guard: $name"
		fail=1
		diagnose
	fi
}
diagnose() {
	echo "     awk is $(command -v awk), the last run exited ${rc:-unset}, its stdout and stderr follow"
	sed 's/^/     out: /' "$dir/out" 2>/dev/null | head -n 5
	sed 's/^/     err: /' "$dir/err" 2>/dev/null | head -n 5
}
runs() {
	rc=0
	sh "$guard" "$1" >"$dir/out" 2>"$dir/err" || rc=$?
}
two_lines() { [ "$(wc -l <"$dir/err" | tr -d ' ')" = 2 ] && sed -n 1p "$dir/err" | grep -q '^refused: ' && sed -n 2p "$dir/err" | grep -q '^instead: '; }
refused() { runs "$1"; [ "$rc" = 2 ] && two_lines && [ ! -s "$dir/out" ]; }
allowed() { runs "$1"; [ "$rc" = 0 ] && [ ! -s "$dir/err" ]; }

while IFS= read -r line; do
	name="refuses: $line"
	check refused "$line"
done <<'EOF'
make test
make ci
make check
cd /home/me/moor && make ci
CI_JOBS=2 make ci-unit
sh scripts/host-slot.sh make test-docker
make test-docker
make test-map
make test-store && make lint
make -j4 test-no-portal
timeout 600 nice -n 10 make test-no-portal
env MOOR_HOST_NICE=0 make ci-store
bash -c "cd x && make ci"
WHOLE=full make ci
make ci WHOLE=
make test-docker RUN=
echo start; make ci-store 2>&1 | tail -20
go test ./...
go test -race -count=1 ./...
go test -count=1 ./cmd/... ./internal/...
go test -count=1 ./a ./b ./c ./d
go test -race ./a/... ./b ./c
cd /home/me/moor && GOFLAGS=-trimpath go test ./... 2>&1 | tail -5
sh scripts/host-slot.sh go test -race -count=1 ./...
go test -tags realrun ./e2e
go test -tags=docker ./internal/adapter/docker/...
cd e2e && go test -tags "browser realrun" ./cmd/runner/
EOF

while IFS= read -r line; do
	name="allows: $line"
	check allowed "$line"
done <<'EOF'
make test-changed
make test-quick QUICK_PKGS=./internal/web/...
make lint
make lint-selftest
make test-docker RUN='TestBoxStart|TestBoxStop'
make test-docker SHARD=2/5
make test-map MAP_PKGS=./cmd/portal
RUN=TestBoxStart make test-docker
make ci-unit UNIT_PART=light
make test-store STORE_SHARD=3/4
make ci-store STORE_SHARD=1/4
WHOLE='release check before tagging' make ci
make ci WHOLE="full gate before the release"
env WHOLE='release check before tagging' make test
go test -run TestFoo ./...
go test ./cmd/portal
go test -race -count=1 ./cmd/portal ./internal/web
go test -count=1 ./e2e
cd e2e && go test -tags realrun -run TestAsk ./e2e
go test -tags docker -run '^(TestA|TestB)$' ./internal/adapter/docker/...
go test -list '.*' ./...
sh scripts/host-slot.sh make test-docker RUN=TestBoxStart
make test-docker RUN=TestA 2>&1 | tail -5
git commit -m "make ci passes"
echo make ci
grep -r "go test ./..." doc/
go build ./... && go vet ./...
go test -count=1 ./cmd/portal > /tmp/out.txt
EOF

name="a refused line names the narrow command"
refused 'make test' && grep -q 'make test-changed' "$dir/err" && echo "ok   agent-test-guard: $name" || { echo "FAIL agent-test-guard: $name"; fail=1; diagnose; }
name="a refused Docker line names make test-docker RUN"
refused 'go test -tags realrun ./e2e' && grep -q "make test-docker RUN=" "$dir/err" && echo "ok   agent-test-guard: $name" || { echo "FAIL agent-test-guard: $name"; fail=1; diagnose; }
name="a one-word WHOLE is named in the refusal"
refused 'WHOLE=full make ci' && grep -q "WHOLE='full' is not a reason in words" "$dir/err" && echo "ok   agent-test-guard: $name" || { echo "FAIL agent-test-guard: $name"; fail=1; diagnose; }
name="a WHOLE reason is not refused for go test either"
allowed "WHOLE='reason in words' go test -race ./..." && echo "ok   agent-test-guard: $name" || { echo "FAIL agent-test-guard: $name"; fail=1; diagnose; }

hook() { printf '{"session_id":"s1","hook_event_name":"PreToolUse","tool_name":"%s","tool_input":%s}' "$1" "$2" | sh "$guard" >"$dir/out" 2>"$dir/err"; }
hook_rc() { rc=0; hook "$@" || rc=$?; }
name="a hook payload holding make ci is refused on stderr with exit 2"
hook_rc Bash '{"command":"make ci","description":"run the gate"}'
{ [ "$rc" = 2 ] && two_lines && [ ! -s "$dir/out" ]; } && echo "ok   agent-test-guard: $name" || { echo "FAIL agent-test-guard: $name"; fail=1; diagnose; }
name="a hook payload holding make test-changed is allowed"
hook_rc Bash '{"command":"make test-changed"}'
[ "$rc" = 0 ] && echo "ok   agent-test-guard: $name" || { echo "FAIL agent-test-guard: $name"; fail=1; diagnose; }
name="a hook payload with escaped quotes and a newline is read"
hook_rc Bash '{"command":"cd x\nbash -c \"make ci\""}'
[ "$rc" = 2 ] && echo "ok   agent-test-guard: $name" || { echo "FAIL agent-test-guard: $name"; fail=1; diagnose; }
name="a hook payload with the command after other keys is read"
hook_rc Bash '{"description":"tests","timeout":120000,"command":"go test -race -count=1 ./..."}'
[ "$rc" = 2 ] && echo "ok   agent-test-guard: $name" || { echo "FAIL agent-test-guard: $name"; fail=1; diagnose; }
name="a hook payload for a tool with no command is allowed"
hook_rc Read '{"file_path":"/home/me/moor/Makefile"}'
[ "$rc" = 0 ] && echo "ok   agent-test-guard: $name" || { echo "FAIL agent-test-guard: $name"; fail=1; diagnose; }
name="a command read from stdin is judged like an argument"
rc=0
printf 'cd x && make ci\n' | sh "$guard" >/dev/null 2>"$dir/err" || rc=$?
{ [ "$rc" = 2 ] && two_lines; } && echo "ok   agent-test-guard: $name" || { echo "FAIL agent-test-guard: $name"; fail=1; diagnose; }
name="an empty command is allowed"
rc=0
printf '' | sh "$guard" >/dev/null 2>&1 || rc=$?
[ "$rc" = 0 ] && echo "ok   agent-test-guard: $name" || { echo "FAIL agent-test-guard: $name"; fail=1; diagnose; }
echo "agent-test-guard: $total command lines judged"
exit "$fail"
