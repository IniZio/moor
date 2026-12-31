#!/bin/sh
# Drives docker-scope.sh with path lists whose verdict is known, checks that scripts/docker-scope.pkgs still says what go list says the Docker tests reach, and that the shard lists it prints are the shards test-shard.sh holds.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/.." && pwd)
scope=$here/docker-scope.sh
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
fail=0
check() {
	name=$1
	shift
	if "$@"; then echo "ok   docker-scope: $name"; else echo "FAIL docker-scope: $name"; fail=1; fi
}
verdict_of() { printf '%s\n' "$@" | sh "$scope" -; }
says() {
	want=$1
	shift
	got=$(verdict_of "$@")
	[ "$got" = "$want" ] || { echo "     $* gave $got, want $want" >&2; return 1; }
}

while IFS=: read -r want paths; do
	[ -n "$want" ] || continue
	# shellcheck disable=SC2086
	check "$want: $paths" says "$want" $paths
done <<'EOF'
none:README.md doc/design.md deploy/chart/values.yaml lint/selftest.sh .golangci.yml images/README.md
none:.github/workflows/cd.yaml .github/workflows/ci-cache.yaml scripts/test-store.sh scripts/docker-scope.sh
none:cmd/devseed/main.go internal/terms/terms.go internal/domain/storetest/store.go
none:internal/domain/task_test.go internal/web/home_test.go internal/adapter/store/store_test.go
shards:e2e/runner_test.go e2e/testdata/tcpfwd/main.go cmd/runner/main.go cmd/runner/turn_test.go scripts/lock-diff
shards:internal/runner/runner.go internal/machine/machine.go internal/adapter/store/migrations/001.sql
none:internal/web/home.go internal/web/static/app.js cmd/portal/main.go
shards:internal/web/home.go internal/runner/exec.go
shards:internal/adapter/transcript/testdata/claude.jsonl
phone:images/phone/Dockerfile images/phone/VERSION images/phone/phone-run images/box/phone internal/adapter/docker/phone_test.go
both:go.mod go.sum Makefile .github/workflows/ci.yaml .github/actions/go-cache/action.yml
both:images/box/Dockerfile images/box/desktop/box-desktop images/desk/AGENTS.md images/proxy/Dockerfile
both:internal/adapter/docker/box.go internal/adapter/docker/box_test.go internal/domain/task.go internal/wire/wire.go cmd/box/main.go
both:scripts/test-docker.sh scripts/test-shard.sh scripts/host-slot.sh scripts/with-postgres.sh
both:some/new/place.txt internal/newpackage/new.go
none:internal/newpackage/new_test.go
both:README.md images/box/Dockerfile
phone:internal/web/home.go images/phone/Dockerfile
both:internal/runner/exec.go images/phone/Dockerfile
phone:README.md images/phone/Dockerfile
shards:README.md e2e/runner_test.go
EOF
check "no path at all needs nothing" says none ""

is_verdict() { case $(sh "$scope" "$1") in none | shards | phone | both) return 0 ;; *) return 1 ;; esac; }
check "a git ref gives one verdict" is_verdict HEAD

# The phone shard is the one test-shard.sh says holds TestBoxPhone, and the shards verdict is every other shard.
shard_lists() {
	all=$(sh "$scope" --shards both)
	n=$(printf '%s' "$all" | tr ',' '\n' | grep -c .)
	k=1
	while [ "$k" -le "$n" ]; do
		part="\"$k/$n\""
		if sh "$here/test-shard.sh" "$k/$n" --holds TestBoxPhone; then
			[ "$(sh "$scope" --shards phone)" = "[$part]" ] || return 1
			! sh "$scope" --shards shards | grep -qF "$part" || return 1
		else
			sh "$scope" --shards shards | grep -qF "$part" || return 1
			! sh "$scope" --shards phone | grep -qF "$part" || return 1
		fi
		k=$((k + 1))
	done
	[ "$(sh "$scope" --shards none)" = '[]' ]
}
check "the shard lists of each verdict follow test-shard.sh" shard_lists

reaches_shards() {
	case $(verdict_of "$1/probe.go") in shards | both) return 0 ;; *) return 1 ;; esac
}
sh "$scope" --derive >"$dir/derived"
while read -r class path rest; do
	case "$class" in
	phone) check "$path reaches the phone test" says both "$path/probe.go" ;;
	shards) check "$path reaches the Docker shards" reaches_shards "$path" ;;
	wait) check "$path is shared by every package and waits for develop" says none "$path/probe.go" ;;
	built) check "$path is only built by the Docker tests and waits for develop" says none "$path/probe.go" ;;
	none) check "$path reaches no Docker test" says none "$path/probe.go" ;;
	script) check "$path counts as $rest" says "$rest" "$path" ;;
	esac
done <"$dir/derived"
stale() {
	diff -u "$root/scripts/docker-scope.pkgs" "$dir/derived" >&2 || { echo "     run: sh scripts/docker-scope.sh --derive > scripts/docker-scope.pkgs" >&2; return 1; }
}
check "scripts/docker-scope.pkgs is what --derive prints" stale
[ "$fail" -eq 0 ]
