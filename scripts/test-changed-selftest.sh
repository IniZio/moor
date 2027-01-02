#!/bin/sh
# Drives test-changed.sh in a throwaway repository: a change that breaks a lint rule fails the run and the last line names golangci-lint, a clean change passes, and a missing golangci-lint fails with the make target that installs it.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
fail=0
check() {
	name=$1
	shift
	if "$@"; then echo "ok   test-changed: $name"; else echo "FAIL test-changed: $name"; fail=1; sed 's/^/     | /' "$dir/out" "$dir/err" | tail -n 12; fi
}
repo=$dir/repo
mkdir -p "$repo/scripts" "$repo/calc"
cp "$here/test-changed.sh" "$here/docker-scope.sh" "$here/docker-scope.pkgs" "$repo/scripts/"
cat >"$repo/go.mod" <<'EOF'
module example.com/m

go 1.26
EOF
cat >"$repo/.golangci.yml" <<'EOF'
version: "2"
linters:
  default: none
  enable:
    - gocognit
  settings:
    gocognit:
      min-complexity: 10
EOF
cat >"$repo/calc/calc.go" <<'EOF'
package calc

func Add(a, b int) int { return a + b }
EOF
cat >"$repo/calc/calc_test.go" <<'EOF'
package calc

import "testing"

func TestAdd(t *testing.T) {
	if Add(1, 2) != 3 {
		t.Fatal("add")
	}
}
EOF
git="git -C $repo -c user.name=t -c user.email=t@t -c commit.gpgsign=false"
$git init -q
$git add -A
$git commit -q -m init
export MOOR_TEST_MAP_DIR=$dir/cache MOOR_TEST_POSTGRES_DSN=unused MAKE=true BASE=$($git rev-parse HEAD)
unset RUN
run() { (cd "$repo" && sh scripts/test-changed.sh) >"$dir/out" 2>"$dir/err" || return 1; }
lastline() { tail -n 1 "$dir/out"; }
says() { lastline | grep -qF -- "$1"; }
reset() { $git checkout -q -- . && $git clean -q -fd; }

echo 'func Sub(a, b int) int { return a - b }' >>"$repo/calc/calc.go"
check "a clean change passes" run
check "the last line says one package was linted" says "golangci-lint 1 package"
reset

cat >>"$repo/calc/calc.go" <<'EOF'

func Tangle(a, b, c int) int {
	n := 0
	for i := 0; i < a; i++ {
		if i > b {
			for j := 0; j < c; j++ {
				if j > i {
					n++
				} else if j < b {
					n--
				}
			}
		}
	}
	return n
}
EOF
check "a function over the complexity limit fails" sh -c "! (cd '$repo' && sh scripts/test-changed.sh) >'$dir/out' 2>'$dir/err'"
check "the last line says FAILED and names golangci-lint" sh -c "tail -n 1 '$dir/out' | grep -q 'test-changed: FAILED.*golangci-lint 1 package'"
check "the output names the rule" grep -q gocognit "$dir/out" "$dir/err"
reset

# A test-only change is linted too.
cat >>"$repo/calc/calc_test.go" <<'EOF'

func TestTangle(t *testing.T) {
	n := 0
	for i := 0; i < 3; i++ {
		if i > 0 {
			for j := 0; j < 3; j++ {
				if j > i {
					n++
				} else if j < 1 {
					n--
				}
			}
		}
	}
	if n == 99 {
		t.Fatal("tangle")
	}
}
EOF
check "a test-only change over the limit fails" sh -c "! (cd '$repo' && sh scripts/test-changed.sh) >'$dir/out' 2>'$dir/err'"
check "the last line names golangci-lint" says "golangci-lint 1 package"
reset

mkdir "$repo/e2e"
echo 'package e2e' >"$repo/e2e/doc.go"
$git add -A
$git commit -q -m e2e
cat >"$repo/e2e/page_browser_test.go" <<'EOF'
//go:build browser

package e2e

import "testing"

func TestAPageInABrowser(t *testing.T) {}
EOF
check "a changed browser test is named for make test-docker" sh -c "(cd '$repo' && BASE=$($git rev-parse HEAD) DOCKER_TEST_PKGS=./e2e/... sh scripts/test-changed.sh) >'$dir/out' 2>'$dir/err'; grep -qF \"make test-docker RUN='^(TestAPageInABrowser)\$'\" '$dir/out'"
reset

# A PATH that holds the tools test-changed needs but not golangci-lint.
bin=$dir/bin
mkdir "$bin"
for c in sh go git make sed awk grep sort cut tr paste date mktemp dirname basename ls cat find wc head tail mv rm; do
	p=$(command -v "$c") && ln -s "$p" "$bin/$c"
done
echo 'func Sub(a, b int) int { return a - b }' >>"$repo/calc/calc.go"
check "with no golangci-lint the run fails" sh -c "! (cd '$repo' && PATH='$bin' sh scripts/test-changed.sh) >'$dir/out' 2>'$dir/err'"
check "and says which make target installs it" grep -q 'make setup-golangci-lint' "$dir/err"
reset
exit "$fail"
