#!/bin/sh
set -eu
[ $# -eq 3 ] || { echo "usage: $0 IMAGE TAG_A TAG_B" >&2; exit 2; }

layers() {
	digest=$(docker buildx imagetools inspect --raw "$1:$2" |
		jq -r '[.manifests[] | select(.platform.os == "linux" and .platform.architecture == "amd64")][0].digest')
	docker buildx imagetools inspect --raw "$1@$digest" | jq -r '.layers[] | "\(.digest) \(.size)"'
}

a=$(mktemp) b=$(mktemp)
trap 'rm -f "$a" "$b"' EXIT
layers "$1" "$2" >"$a"
layers "$1" "$3" >"$b"
awk -v img="$1" -v ta="$2" -v tb="$3" '
	NR == FNR { held[$1] = 1; next }
	{ total++; bytes += $2; if ($1 in held) { shared++; sbytes += $2 } }
	END { printf "%s:%s shares %d of %d layers and %.0f of %.0f MB with %s\n", img, ta, shared, total, sbytes / 1e6, bytes / 1e6, tb }
' "$b" "$a"
