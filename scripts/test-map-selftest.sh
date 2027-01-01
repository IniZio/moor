#!/bin/sh
# Drives test-changed.sh and test-map.sh in a throwaway repository: with no map every test of a changed package runs, with a map only the tests that reach the change do, a change the map cannot trace runs the whole package, a map older than HEAD still counts what changed since it, and a selected test that fails fails the run.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/.." && pwd)
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
fail=0
check() {
	name=$1
	shift
	if "$@"; then echo "ok   test-map: $name"; else echo "FAIL test-map: $name"; fail=1; sed 's/^/     | /' "$dir/out" "$dir/err" | tail -n 12; fi
}
(cd "$root" && go build -o "$dir/testimpact" ./cmd/testimpact)
repo=$dir/repo
mkdir -p "$repo/scripts" "$repo/calc"
cp "$here/test-changed.sh" "$here/test-map.sh" "$here/docker-scope.sh" "$here/docker-scope.pkgs" "$repo/scripts/"
cat >"$repo/go.mod" <<'EOF'
module example.com/m

go 1.26
EOF
cat >"$repo/calc/calc.go" <<'EOF'
package calc

func Add(a, b int) int { return a + b }

func Mul(a, b int) int { return a * b }
EOF
cat >"$repo/calc/calc_test.go" <<'EOF'
package calc

import "testing"

func TestAdd(t *testing.T) {
	if Add(1, 2) != 3 {
		t.Fatal("add")
	}
}

func TestMul(t *testing.T) {
	if Mul(2, 3) != 6 {
		t.Fatal("mul")
	}
}
EOF
git="git -C $repo -c user.name=t -c user.email=t@t -c commit.gpgsign=false"
$git init -q
$git add -A
$git commit -q -m init
base=$($git rev-parse HEAD)
export MOOR_TEST_MAP_DIR=$dir/cache MOOR_TESTIMPACT=$dir/testimpact MOOR_TEST_POSTGRES_DSN=unused MAKE=true BASE=$base
unset RUN
run() { (cd "$repo" && sh scripts/test-changed.sh) >"$dir/out" 2>"$dir/err" || return 1; }
lastline() { tail -n 1 "$dir/out"; }
says() { lastline | grep -qF -- "$1"; }
reset() { $git checkout -q -- . && $git clean -q -fd; }
subst() { sed "$1" "$repo/calc/calc.go" >"$repo/calc/calc.go.new" && mv "$repo/calc/calc.go.new" "$repo/calc/calc.go"; }

printf '\nfunc Mul2(a int) int { return a * 2 }\n' >>"$repo/calc/calc.go"
check "with no map the whole package runs" run
check "with no map the last line says every test ran" sh -c "tail -n 1 '$dir/out' | grep -q 'Ran: go test calc' && ! tail -n 1 '$dir/out' | grep -q 'test map'"
reset

(cd "$repo" && sh scripts/test-map.sh build ./calc) >"$dir/out" 2>"$dir/err" || { cat "$dir/err"; exit 1; }
check "the map is kept under its package and commit" test -f "$dir/cache/calc@$base.map.gz"
check "test-map.sh finds it" test "$(cd "$repo" && sh scripts/test-map.sh find ./calc)" = "$dir/cache/calc@$base.map.gz"

subst 's/return a \* b }/return a*b + 0 }/'
check "a change in one function passes" run
check "the last line says one of two tests ran" says "1 of 2 tests, selected by the test map"
reset

awk '/^func Mul/ { print "// Mul multiplies." } { print }' "$repo/calc/calc.go" >"$repo/calc/calc.go.new" && mv "$repo/calc/calc.go.new" "$repo/calc/calc.go"
check "a comment passes" run
check "a comment reaches no test, so the package only compiles" says "0 of 2 tests"
reset

printf '\nfunc init() {}\n' >>"$repo/calc/calc.go"
check "an init function passes" run
check "the map cannot narrow it, so the line says so" grep -q 'cannot narrow this change' "$dir/out"
check "and every test runs" sh -c "tail -n 1 '$dir/out' | grep -q 'Ran: go test calc' && ! tail -n 1 '$dir/out' | grep -q 'test map'"
reset

subst 's/return a \* b }/return a*b + 1 }/'
check "a change that breaks a test fails" sh -c "! (cd '$repo' && sh scripts/test-changed.sh) >'$dir/out' 2>'$dir/err'"
check "the failure is in the last line" says "test-changed: FAILED"
check "and it ran the test the change reaches" grep -q 'FAIL: TestMul' "$dir/out"
reset

$git commit -q --allow-empty -m "later"
subst 's/return a + b }/return a + b + 0 }/'
$git commit -q -am "an add change newer than the map"
subst 's/return a \* b }/return a*b + 0 }/'
check "a map older than HEAD passes" run
check "it selects what changed since the map too" says "2 of 2 tests"
reset

check "a repository with no origin/develop and no map still says why" sh -c "! (cd '$repo' && BASE=nonesuch sh scripts/test-changed.sh) >/dev/null 2>&1"
exit "$fail"
