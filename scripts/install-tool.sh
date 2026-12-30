#!/bin/sh
set -eu
[ $# -eq 5 ] || { echo "usage: install-tool.sh DEST URL SHA256 MEMBER GOREF (SHA256 empty: go install GOREF; MEMBER -: URL is the binary)" >&2; exit 2; }
dest=$1 url=$2 sum=$3 member=$4 goref=$5
mkdir -p "$(dirname "$dest")"
work=$(mktemp -d "$dest.XXXXXX")
trap 'rm -rf "$work"' EXIT
if [ -z "$sum" ]; then
	echo "install-tool: no pinned binary for this platform, building $goref" >&2
	GOTOOLCHAIN=auto GOBIN=$work go install "$goref"
	set -- "$work"/*
	mv "$1" "$dest"
	exit
fi
curl -fsSLo "$work/download" "$url" || { echo "install-tool: cannot download $url" >&2; exit 1; }
got=$( (sha256sum "$work/download" 2>/dev/null || shasum -a 256 "$work/download") | cut -d' ' -f1)
[ "$got" = "$sum" ] || { echo "install-tool: checksum of $url differs from the pin" >&2; exit 1; }
if [ "$member" = - ]; then
	mv "$work/download" "$work/tool"
else
	tar -xzOf "$work/download" "$member" >"$work/tool"
fi
chmod +x "$work/tool"
mv "$work/tool" "$dest"
