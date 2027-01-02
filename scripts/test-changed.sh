#!/bin/sh
# test-changed tests what this worktree changed since its merge base with origin/develop, committed or not, and says what it left for GitHub.
# Go: the packages that hold a changed file, not their importers, with Go's test cache on and no -race. A package whose only changes are _test.go files runs just the Test functions those files declare.
# Docker tests never run here unless RUN names them; the Docker tests in changed files are printed as a command to copy.
# RUN='regex' is passed to go test -run for the Go packages and, when it names Docker tests, to make test-docker.
set -eu
root=$(cd "$(dirname "$0")/.." && pwd)
cd "$root"

now() {
	t=$(date +%s%N 2>/dev/null || true)
	case "$t" in "" | *N*) t=$(($(date +%s) * 1000000000)) ;; esac
	echo "$t"
}
start=$(now)
elapsed() {
	ms=$((($(now) - start) / 1000000))
	printf '%d.%d s' $((ms / 1000)) $((ms % 1000 / 100))
}
tmp=$(mktemp -d "${TMPDIR:-/tmp}/moor-test-changed.XXXXXX")
trap 'rm -rf "$tmp"' EXIT
make=${MAKE:-make}
run=${RUN:-}
docker_pkgs=${DOCKER_TEST_PKGS:-./internal/adapter/docker/... ./cmd/runner/... ./e2e/...}
status=0
ran=
left="importers of what you changed, every other package, the race detector, the Docker tests"
did() { ran="${ran:+$ran; }$1"; }
scope=none
finish() {
	verdict=passed
	[ "$status" -eq 0 ] || verdict=FAILED
	shards=$(sh "$root/scripts/docker-scope.sh" --shards "$scope" | tr -d '[]"' | tr ',' ' ')
	echo "test-changed: $verdict. Ran: ${ran:-nothing}. Left for GitHub: $left. Docker shards a pull request runs for this change: ${shards:-none}, and develop runs all five after the merge. Took $(elapsed)."
	exit "$status"
}

base=
for ref in ${BASE:-origin/develop} develop; do
	if base=$(git merge-base HEAD "$ref" 2>/dev/null); then break; fi
	base=
done
[ -n "$base" ] || { echo "test-changed: no origin/develop to compare with, run git fetch origin develop or set BASE=<commit>" >&2; exit 1; }

docker_dirs=
for p in $docker_pkgs; do
	p=${p#./}
	docker_dirs="$docker_dirs ${p%/...}"
done
in_docker() {
	for p in $docker_dirs; do
		case "$1" in "$p" | "$p"/*) return 0 ;; esac
	done
	return 1
}
# test_names prints the Test functions a _test.go file declares, which go test -run can name.
test_names() { sed -n -E 's/^func (Test([A-Z0-9_][A-Za-z0-9_]*)?)\(.*/\1/p' "$1" | grep -vx TestMain || true; }
tagged() { head -n 5 "$1" 2>/dev/null | grep -qE '^//go:build .*(realrun|browser|herdrgolden|docker)'; }
browser() { head -n 5 "$1" 2>/dev/null | grep -qx '//go:build browser'; }

# A RUN that matches a Docker test is handed to make test-docker, which builds the images and runs just those tests.
docker_run=
if [ -n "$run" ]; then
	# shellcheck disable=SC2086
	declared=$(find $docker_dirs -name '*_test.go' 2>/dev/null | while IFS= read -r f; do if ! tagged "$f" || browser "$f"; then test_names "$f"; fi; done)
	if printf '%s\n' "$declared" | grep -Eq "${run%%/*}"; then docker_run=1; fi
fi

changed=$({ git diff --name-only --no-renames "$base" --; git ls-files --others --exclude-standard; } | sort -u)
if [ -z "$changed" ] && [ -z "$docker_run" ]; then
	echo "test-changed: nothing changed since origin/develop, so nothing ran and nothing is left for GitHub. Took $(elapsed)."
	exit 0
fi

scope=$(printf '%s\n' "$changed" | sh "$root/scripts/docker-scope.sh" -)

# Sort each changed file into the Go package it belongs to (the nearest directory with .go files, inside this module) and into the cheap check for its kind.
: >"$tmp/pkgs"
: >"$tmp/checks"
: >"$tmp/tagged"
printf '%s\n' "$changed" | while IFS= read -r f; do
	[ -n "$f" ] || continue
	case "$f" in
	*.md) continue ;;
	*.templ) echo generate-check >>"$tmp/checks" ;;
	internal/web/ui/*.css) echo css >>"$tmp/checks" ;;
	scripts/*.sh | scripts/*.awk) echo "script $f" >>"$tmp/checks" ;;
	scripts/docker-scope.pkgs) echo "script scripts/docker-scope.sh" >>"$tmp/checks" ;;
	lint/* | .golangci.yml) echo lint >>"$tmp/checks" ;;
	.github/workflows/*) echo workflow >>"$tmp/checks" ;;
	deploy/chart/* | deploy/chart-*) echo chart >>"$tmp/checks" ;;
	go.mod | go.sum) echo gomod >>"$tmp/checks" ;;
	Makefile) echo makefile >>"$tmp/checks" ;;
	esac
	case "$f" in
	*_test.go) if tagged "$f" && ! { browser "$f" && in_docker "$(dirname "$f")"; }; then echo "$f" >>"$tmp/tagged"; continue; fi ;;
	esac
	d=$(dirname "$f")
	while :; do
		if [ "$d" != . ] && [ -f "$d/go.mod" ]; then d=; break; fi
		if [ -d "$d" ] && ls "$d"/*.go >/dev/null 2>&1; then break; fi
		if [ "$d" = . ]; then d=; break; fi
		d=$(dirname "$d")
	done
	[ -z "$d" ] || printf '%s\t%s\n' "$d" "$f" >>"$tmp/pkgs"
done

: >"$tmp/whole"
: >"$tmp/narrow"
docker_names=
docker_touched=
for d in $(cut -f1 "$tmp/pkgs" | sort -u); do
	files=$(awk -F'\t' -v d="$d" '$1 == d { print $2 }' "$tmp/pkgs")
	only_tests=1
	names=
	for f in $files; do
		case "$f" in *_test.go) [ ! -f "$f" ] || names="$names $(test_names "$f")" ;; *) only_tests= ;; esac
	done
	if in_docker "$d"; then
		docker_touched="$docker_touched $d"
		[ -z "$only_tests" ] || docker_names="$docker_names $names"
	elif [ -n "$only_tests" ] && [ -n "$names" ]; then
		printf '%s\t%s\n' "$d" "$(echo $names | tr ' ' '|')" >>"$tmp/narrow"
	else
		echo "$d" >>"$tmp/whole"
	fi
done

if [ -s "$tmp/whole" ] || [ -s "$tmp/narrow" ]; then
	if [ ! -f internal/web/static/app.css ] || printf '%s\n' "$changed" | grep -q '^internal/web/'; then
		"$make" --no-print-directory -s internal/web/static/app.css || status=1
	fi
	if [ -z "${MOOR_TEST_POSTGRES_DSN:-}" ]; then
		if dsn=$(sh "$root/scripts/quick-postgres.sh"); then
			MOOR_TEST_POSTGRES_DSN=$dsn
			export MOOR_TEST_POSTGRES_DSN
		else
			echo "test-changed: no Postgres, so the store and portal tests skip" >&2
		fi
	fi
fi
# A package with a test map runs only the tests that reach its changed lines (scripts/test-map.sh, CONTRIBUTING.md "The test map"). The map answers "all" for a change it cannot trace, and then the package runs whole, as it does with no map.
: >"$tmp/mapped"
if [ -z "$run" ]; then
	ti=
	for d in $({ cat "$tmp/whole"; cut -f1 "$tmp/narrow"; } | sort -u); do
		mf=$(sh scripts/test-map.sh find "./$d" 2>/dev/null) || mf=
		[ -n "$mf" ] || continue
		[ -n "$ti" ] || ti=$(sh scripts/test-map.sh tool 2>/dev/null) || break
		out=$("$ti" select -root "$root" -map "$mf" 2>/dev/null) || continue
		case "$(printf '%s\n' "$out" | sed -n 1p)" in
		"some "*)
			set -- $(printf '%s\n' "$out" | sed -n 1p)
			printf '%s\t%s\t%s\t%s\n' "$d" "$2" "$3" "$(printf '%s\n' "$out" | sed -n 2p)" >>"$tmp/mapped"
			grep -vxF "$d" "$tmp/whole" >"$tmp/whole.next" || true
			mv "$tmp/whole.next" "$tmp/whole"
			awk -F'\t' -v d="$d" '$1 != d' "$tmp/narrow" >"$tmp/narrow.next"
			mv "$tmp/narrow.next" "$tmp/narrow"
			;;
		"all "*) echo "test-changed: the test map of $d cannot narrow this change ($(printf '%s\n' "$out" | sed -n 1p | cut -d' ' -f3-)), so all its tests run" ;;
		esac
	done
fi
gotest() { # label pattern package...
	label=$1
	pattern=$2
	shift 2
	if [ -n "$pattern" ]; then go test -run "$pattern" "$@" || status=1; else go test "$@" || status=1; fi
	did "go test $label"
}
# With RUN set every Go package takes it as -run, in one go test; without it a test-only package takes its own test names.
if [ -n "$run" ] && [ -s "$tmp/narrow" ]; then
	cut -f1 "$tmp/narrow" >>"$tmp/whole"
	: >"$tmp/narrow"
fi
if [ -s "$tmp/whole" ] && [ -z "$run" ]; then
	for d in $(sort -u "$tmp/whole"); do
		count=$(cat "$d"/*_test.go 2>/dev/null | grep -c '^func Test' || true)
		[ "$count" -le 50 ] || echo "test-changed: $d holds $count tests and all of them run. make test-map once lets this run pick the ones your change reaches, and RUN='TestA|TestB' names them."
	done
fi
if [ -s "$tmp/whole" ]; then
	label=$(sort -u "$tmp/whole" | paste -sd' ')
	# shellcheck disable=SC2046
	gotest "$label${run:+ -run $run}" "$run" $(sort -u "$tmp/whole" | sed 's|^|./|')
fi
while IFS='	' read -r d names; do
	[ -n "$d" ] || continue
	gotest "$d (the changed test files' tests only: $(echo "$names" | tr '|' '\n' | wc -l | tr -d ' '))" "^($names)$" "./$d"
done <"$tmp/narrow"

while IFS='	' read -r d n total regex; do
	[ -n "$d" ] || continue
	if [ "$n" -ge "$total" ] || [ "${#regex}" -gt 100000 ]; then
		gotest "$d ($n of $total tests, selected by the test map, so the whole package runs)" "" "./$d"
	elif [ "$n" -eq 0 ]; then
		gotest "$d (0 of $total tests, the map finds none that reach the change, so it only compiles)" '^$' "./$d"
	else
		gotest "$d ($n of $total tests, selected by the test map)" "$regex" "./$d"
	fi
done <"$tmp/mapped"

lint_pkgs=$(cut -f1 "$tmp/pkgs" | sort -u | sed 's|^|./|')
if [ -n "$lint_pkgs" ]; then
	lint_n=$(printf '%s\n' "$lint_pkgs" | wc -l | tr -d ' ')
	if command -v golangci-lint >/dev/null 2>&1; then
		# shellcheck disable=SC2086
		golangci-lint fmt --diff $lint_pkgs || status=1
		# shellcheck disable=SC2086
		golangci-lint run --allow-parallel-runners --concurrency "${LINT_JOBS:-0}" $lint_pkgs || status=1
	else
		echo "test-changed: golangci-lint is not installed, so the packages cannot be linted. Run: make setup-golangci-lint" >&2
		status=1
	fi
	did "golangci-lint $lint_n package$([ "$lint_n" -eq 1 ] || echo s)"
fi

if [ -n "$docker_run" ]; then
	"$make" --no-print-directory test-docker RUN="$run" || status=1
	did "make test-docker RUN='$run'"
elif [ -n "$docker_names" ]; then
	names=$(echo $docker_names | tr ' ' '\n' | sort -u | paste -sd'|')
	echo "test-changed: Docker tests in the files you changed were not run. To run them: make test-docker RUN='^($names)\$'"
elif [ -n "$docker_touched" ]; then
	echo "test-changed: you changed${docker_touched}, whose tests need Docker. Name the ones your change reaches: make test-docker RUN='TestName'"
fi
if [ -s "$tmp/tagged" ]; then
	echo "test-changed: tagged tests ($(paste -sd' ' "$tmp/tagged")) need their build tag and were not run"
fi

# One cheap check per kind of non-Go file.
for kind in $(cut -d' ' -f1 "$tmp/checks" | sort -u); do
	case "$kind" in
	generate-check)
		"$make" --no-print-directory -s generate-check || status=1
		did "make generate-check"
		;;
	css)
		"$make" --no-print-directory -s internal/web/static/app.css || status=1
		did "make internal/web/static/app.css"
		;;
	script)
		for f in $(sed -n 's/^script //p' "$tmp/checks" | sort -u); do
			case "$f" in *.sh) [ ! -f "$f" ] || sh -n "$f" || status=1 ;; esac
			base_name=$(basename "$f")
			base_name=${base_name%.*}
			case "$base_name" in
			agent-guard-lib) selftests="scripts/whole-guard-selftest.sh scripts/agent-test-guard-selftest.sh" ;;
			whole-guard) selftests=scripts/whole-guard-selftest.sh ;;
			*-selftest) selftests=$f ;;
			*) selftests=scripts/$base_name-selftest.sh ;;
			esac
			for t in $selftests; do
				[ ! -f "$t" ] || sh "$t" || status=1
			done
		done
		did "sh -n and the selftest of each changed script"
		;;
	lint)
		"$make" --no-print-directory -s lint-selftest || status=1
		did "make lint-selftest"
		;;
	makefile)
		"$make" --no-print-directory -s scripts-selftest || status=1
		did "make scripts-selftest"
		;;
	workflow)
		sh scripts/ci-matrix-check.sh || status=1
		if command -v actionlint >/dev/null 2>&1; then
			actionlint || status=1
			did "actionlint and ci-matrix-check"
		else
			did "ci-matrix-check"
			left="$left; actionlint (not installed here)"
		fi
		;;
	chart)
		if command -v helm >/dev/null 2>&1; then
			"$make" --no-print-directory -s chart-lint || status=1
			did "make chart-lint"
		else
			left="$left; the chart checks (helm is not installed here)"
		fi
		;;
	gomod)
		go mod tidy -diff || status=1
		did "go mod tidy -diff"
		;;
	esac
done
finish
