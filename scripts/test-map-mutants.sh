#!/bin/sh
# test-map-mutants.sh PKG [COUNT [SEED [decls]]] checks that the test map misses nothing. It changes COUNT random functions, or with decls package-level constants and variables, one at a time, in a throwaway copy of this checkout, runs the whole package, and requires that every test that fails is one the selection named.
set -eu
export LC_ALL=C
here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/.." && pwd)
pkg=${1:?usage: test-map-mutants.sh PKG [COUNT [SEED [decls]]]}
count=${2:-10}
seed=${3:-1}
kind=${4:-}
flag=
[ "$kind" != decls ] || flag=-decls
cd "$root"
map=$(sh scripts/test-map.sh find "$pkg")
[ -n "$map" ] || { echo "test-map-mutants: no map of $pkg, run make test-map first" >&2; exit 1; }
bin=$(sh scripts/test-map.sh tool)
sha=$(basename "$map" | sed 's/.*@//; s/\.map\.gz$//')
copy=$(mktemp -d "${TMPDIR:-/tmp}/moor-mutants.XXXXXX")
cleanup() { git worktree remove --force "$copy" >/dev/null 2>&1 || rm -rf "$copy"; }
trap cleanup EXIT
git worktree add -q --detach "$copy" "$sha"
mkdir -p "$copy/internal/web/static"
[ ! -f internal/web/static/app.css ] || cp internal/web/static/app.css "$copy/internal/web/static/app.css"
cd "$copy"
if [ -z "${MOOR_TEST_POSTGRES_DSN:-}" ]; then
	MOOR_TEST_POSTGRES_DSN=$(sh "$root/scripts/quick-postgres.sh")
	export MOOR_TEST_POSTGRES_DSN
fi
dir=$(mktemp -d)
total=0 killed=0 killers=0 missed=0 skipped=0
"$bin" mutants -map "$map" -n "$count" -seed "$seed" $flag >"$dir/list"
while IFS='	' read -r file key op covering; do
	git checkout -q -- .
	desc=$("$bin" mutate -file "$file" -key "$key" -op "$op" 2>/dev/null) || { skipped=$((skipped + 1)); echo "SKIP $pkg $file $key: no mutation applies"; continue; }
	if ! go vet "$pkg" >/dev/null 2>"$dir/vet"; then
		skipped=$((skipped + 1)); echo "SKIP $pkg $file $key: the mutant does not compile"; continue
	fi
	"$bin" select -root "$copy" -map "$map" -list >"$dir/sel" 2>"$dir/err" || { echo "FAIL $pkg $file $key: select failed: $(cat "$dir/err")"; missed=$((missed + 1)); continue; }
	head=$(sed -n 1p "$dir/sel")
	sed 1d "$dir/sel" | sort -u >"$dir/selected"
	go test -count=1 "$pkg" >"$dir/run" 2>&1 || true
	grep '^--- FAIL: ' "$dir/run" | sed 's/^--- FAIL: \([^ ]*\).*/\1/' | sort -u >"$dir/failing"
	nf=$(grep -c . "$dir/failing" || true)
	miss=0
	case "$head" in
	all*) ;;
	*) miss=$(comm -23 "$dir/failing" "$dir/selected" | grep -c . || true) ;;
	esac
	total=$((total + 1))
	[ "$nf" -eq 0 ] || killed=$((killed + 1))
	killers=$((killers + nf))
	missed=$((missed + miss))
	echo "MUTANT $pkg $file $key ($desc): $(echo "$head" | cut -d' ' -f1-3) failing=$nf missed=$miss"
	[ "$miss" -eq 0 ] || comm -23 "$dir/failing" "$dir/selected" | sed 's/^/   MISSED /'
done <"$dir/list"
git checkout -q -- .
echo "SUMMARY $pkg: mutants $total, killed by at least one test $killed, failing tests in all $killers, missed $missed, skipped $skipped"
[ "$missed" -eq 0 ]
