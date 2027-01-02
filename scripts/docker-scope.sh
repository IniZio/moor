#!/bin/sh
# docker-scope.sh [--why] [BASE|-] says which Docker work a change needs: none, shards (the Docker shards before the last), phone (the last shard, which holds TestBoxPhone alone) or both.
# BASE is a git ref, and the change is what differs from its merge base with HEAD, committed or not. - reads the changed paths from stdin, one per line. --why also prints each path's verdict on stderr.
# docker-scope.sh --shards VERDICT prints the CI matrix of a verdict as JSON, and --derive prints scripts/docker-scope.pkgs from go list.
# A path that no rule names counts as both.
set -eu
root=$(cd "$(dirname "$0")/.." && pwd)
pkgs=$root/scripts/docker-scope.pkgs
SHARDS=5
WAIT="internal/domain"

usage() {
	echo "usage: docker-scope.sh [--why] [BASE|-] | --shards none|shards|phone|both | --derive" >&2
	exit 2
}

shards_of() {
	case "$1" in
	none) echo '[]'; return ;;
	shards) first=1 last=$((SHARDS - 1)) ;;
	phone) first=$SHARDS last=$SHARDS ;;
	both) first=1 last=$SHARDS ;;
	*) usage ;;
	esac
	out=
	i=$first
	while [ "$i" -le "$last" ]; do
		out="${out:+$out,}\"$i/$SHARDS\""
		i=$((i + 1))
	done
	echo "[$out]"
}

derive() {
	cd "$root"
	export LC_ALL=C
	mod=$(go list -m)
	tmp=$(mktemp -d "${TMPDIR:-/tmp}/moor-docker-scope.XXXXXX")
	trap 'rm -rf "$tmp"' EXIT
	deps() {
		go list -deps -test -f '{{if not .Standard}}{{.ImportPath}}{{end}}' "$@" | awk -v m="$mod" '
			{ sub(/ .*/, ""); sub(/\.test$/, ""); sub(/_test$/, "") }
			$0 == m { print "."; next }
			index($0, m "/") == 1 { print substr($0, length(m) + 2) }' | sort -u
	}
	test_pkgs=$(sed -n 's/^DOCKER_TEST_PKGS := //p' Makefile)
	image_cmds=$(sed -n '/^binaries:/,/^$/p' Makefile | grep -o './cmd/[a-z]*' | sort -u | paste -sd' ')
	built_cmds=$(grep -rhoE 'build\(t, "cmd/[a-z]+"\)' --include='*_test.go' e2e | sed -E 's|build\(t, "(.*)"\)|./\1|' | sort -u | paste -sd' ')
	# shellcheck disable=SC2086
	{
		deps ./internal/adapter/docker/... $image_cmds >"$tmp/phone"
		deps $test_pkgs ./cmd/sshrelay ./internal/adapter/shadowforge ./e2e/testdata/upstream ./e2e/testdata/gitserver ./e2e/testdata/tcpfwd | grep -vxFf "$tmp/phone" >"$tmp/shards" || true
		cat "$tmp/phone" "$tmp/shards" >"$tmp/seen"
		deps $built_cmds | grep -vxFf "$tmp/seen" >"$tmp/built" || true
	}
	for p in $test_pkgs; do p=${p#./}; echo "tests ${p%/...}"; done | sort -u
	for class in phone shards built; do sed "s/^/$class /" "$tmp/$class"; done | awk -v w="$WAIT" 'BEGIN { n = split(w, a, " "); for (i = 1; i <= n; i++) wait[a[i]] = 1 } $2 in wait { $1 = "wait" } { print }'
	cat "$tmp/phone" "$tmp/shards" "$tmp/built" | sort -u >"$tmp/seen"
	go list ./... | awk -v m="$mod" '$0 == m { print "."; next } index($0, m "/") == 1 { print substr($0, length(m) + 2) }' | sort -u | grep -vxFf "$tmp/seen" | sed 's/^/none /' || true
	{ grep -E '^(HOST_SLOT|WHOLE_GUARD|TEST_IMAGES)' Makefile; sed -n '/^test-docker/,/^$/p' Makefile; cat internal/adapter/docker/*_test.go; } | script_refs | script_closure >"$tmp/script-phone"
	{ cat e2e/*_test.go cmd/runner/*_test.go; } | script_refs | script_closure | grep -vxFf "$tmp/script-phone" >"$tmp/script-shards" || true
	sed 's|^|script |; s|$| both|' "$tmp/script-phone"
	sed 's|^|script |; s|$| shards|' "$tmp/script-shards"
}

script_refs() { grep -oE 'scripts/[A-Za-z0-9._-]+' | sort -u; }

script_closure() {
	todo=$(mktemp "${TMPDIR:-/tmp}/moor-docker-scope-todo.XXXXXX")
	done_=$(mktemp "${TMPDIR:-/tmp}/moor-docker-scope-done.XXXXXX")
	cat >"$todo"
	while next=$(grep -vxFf "$done_" "$todo" | head -n 1) && [ -n "$next" ]; do
		echo "$next" >>"$done_"
		[ -f "$next" ] || continue
		{ grep -oE 'scripts/[A-Za-z0-9._-]+' "$next" || true; grep -oE '\$here/[A-Za-z0-9._-]+' "$next" | sed 's|^\$here/|scripts/|' || true; } >>"$todo"
	done
	while read -r f; do [ ! -f "$f" ] || echo "$f"; done <"$done_" | sort -u
	rm -f "$todo" "$done_"
}

case "${1:-}" in
--derive) derive; exit 0 ;;
--shards) [ $# -eq 2 ] || usage; shards_of "$2"; exit 0 ;;
-h | --help) usage ;;
esac
why=
if [ "${1:-}" = --why ]; then
	why=1
	shift
fi
[ $# -le 1 ] || usage
src=${1:-origin/develop}

changed() {
	if [ "$src" = - ]; then cat; return; fi
	base=
	for ref in "$src" develop; do
		if base=$(git -C "$root" merge-base HEAD "$ref" 2>/dev/null); then break; fi
		base=
	done
	[ -n "$base" ] || return 1
	{ git -C "$root" diff --name-only --no-renames "$base" --; git -C "$root" ls-files --others --exclude-standard; } | sort -u
}
if ! list=$(changed); then
	echo "docker-scope: no $src to compare with, so every Docker test counts" >&2
	echo both
	exit 0
fi

printf '%s\n' "$list" | awk -v why="$why" '
	function dirof(p,  i) { i = match(p, /\/[^\/]*$/); return i ? substr(p, 1, i - 1) : "." }
	function pkgclass(p,  d) {
		d = dirof(p)
		while (1) {
			if (d in cls) return cls[d]
			if (d == ".") return ""
			d = dirof(d)
		}
	}
	function classify(p,  c, t) {
		if (p ~ /^images\/phone\// || p == "images/box/phone" || p == "internal/adapter/docker/phone_test.go") return "phone"
		if (p == "images/README.md" || (p ~ /\.md$/ && p !~ /^images\//) || p ~ /^(doc|deploy|lint|assets)\//) return "none"
		if (p == ".github/workflows/cd.yaml" || p == ".github/workflows/ci-cache.yaml") return "none"
		if (p ~ /^images\//) return "both"
		if (p ~ /^scripts\//) return (p in script) ? script[p] : "none"
		if (p !~ /\//) return (p == "go.mod" || p == "go.sum" || p == "Makefile") ? "both" : "none"
		if (p ~ /_test\.go$/) {
			t = 0
			for (d in tests) if (p ~ ("^" d "/")) t = 1
			if (!t) return "none"
		}
		c = pkgclass(p)
		if (c == "none") return "none"
		if (c == "phone") return "both"
		if (c == "shards") return "shards"
		if (c == "built" || c == "wait") return "none"
		return "both"
	}
	FILENAME == ARGV[1] {
		if ($1 == "tests") tests[$2] = 1
		else if ($1 == "script") script[$2] = $3
		else cls[$2] = $1
		next
	}
	NF {
		c = classify($0)
		if (why) print "docker-scope: " c " " $0 > "/dev/stderr"
		if (c == "both") { s = 1; ph = 1 } else if (c == "shards") s = 1; else if (c == "phone") ph = 1
	}
	END { print (s && ph) ? "both" : s ? "shards" : ph ? "phone" : "none" }
' "$pkgs" -
