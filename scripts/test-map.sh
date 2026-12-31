#!/bin/sh
# test-map.sh build [PKG...] | find PKG | tool: the per-test coverage maps that make test-changed reads. See CONTRIBUTING.md, "The test map".
set -eu
root=$(cd "$(dirname "$0")/.." && pwd)
cd "$root"
cache=${MOOR_TEST_MAP_DIR:-${XDG_CACHE_HOME:-$HOME/.cache}/moor/test-map}
default_pkgs="./cmd/portal ./internal/web ./internal/adapter/store ./internal/domain"
keep=${MOOR_TEST_MAP_KEEP:-4}
make=${MAKE:-make}

slug() { printf '%s' "${1#./}" | tr '/' '_'; }

# tool prints the path of the testimpact command, built once per version of its source.
tool() {
	if [ -n "${MOOR_TESTIMPACT:-}" ]; then
		echo "$MOOR_TESTIMPACT"
		return 0
	fi
	sum=$(cat cmd/testimpact/*.go internal/testimpact/*.go internal/testimpact/gotest/*.go | cksum | cut -d' ' -f1)
	bin="$cache/bin/testimpact-$sum"
	if [ ! -x "$bin" ]; then
		mkdir -p "$cache/bin"
		go build -o "$bin.$$" ./cmd/testimpact || return 1
		mv "$bin.$$" "$bin"
		ls -t "$cache"/bin/testimpact-* 2>/dev/null | tail -n +4 | xargs rm -f
	fi
	echo "$bin"
}

# find prints the newest map of PKG whose commit this repository has, preferring one that HEAD descends from.
find_map() {
	fallback=
	for f in $(ls -t "$cache/$(slug "$1")"@*.map.gz 2>/dev/null); do
		sha=${f##*@}
		sha=${sha%.map.gz}
		git cat-file -e "$sha^{commit}" 2>/dev/null || continue
		if git merge-base --is-ancestor "$sha" HEAD 2>/dev/null; then
			echo "$f"
			return 0
		fi
		[ -n "$fallback" ] || fallback=$f
	done
	[ -z "$fallback" ] || echo "$fallback"
}

build() {
	[ $# -gt 0 ] || set -- $default_pkgs
	git diff --quiet HEAD -- || { echo "test-map: the working tree differs from HEAD, and a map is the tests' view of one commit, so commit or stash first" >&2; exit 1; }
	sha=$(git rev-parse HEAD)
	bin=$(tool)
	"$make" --no-print-directory -s internal/web/static/app.css
	if [ -z "${MOOR_TEST_POSTGRES_DSN:-}" ]; then
		MOOR_TEST_POSTGRES_DSN=$(sh scripts/quick-postgres.sh) || { echo "test-map: the store and portal tests need Postgres, and none started" >&2; exit 1; }
		export MOOR_TEST_POSTGRES_DSN
	fi
	start=$(date +%s)
	for pkg in "$@"; do
		out="$cache/$(slug "$pkg")@$sha.map.gz"
		if [ -f "$out" ] && [ -z "${FORCE:-}" ]; then
			echo "test-map: $pkg is already mapped at $(echo "$sha" | cut -c1-9)"
			continue
		fi
		"$bin" collect -root "$root" -target "$pkg" -out "$out"
		ls -t "$cache/$(slug "$pkg")"@*.map.gz | tail -n +$((keep + 1)) | xargs -r rm -f
	done
	echo "test-map: $# packages in $(($(date +%s) - start)) s, kept in $cache"
}

case "${1:-}" in
build) shift; build "$@" ;;
find) [ $# -eq 2 ] || { echo "usage: test-map.sh find PKG" >&2; exit 2; }; find_map "$2" ;;
tool) tool ;;
*) echo "usage: test-map.sh build [PKG...] | find PKG | tool" >&2; exit 2 ;;
esac
