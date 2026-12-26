#!/bin/sh
set -eu
here=$(cd "$(dirname "$0")" && pwd)
dir=$here/chart-schemas
. "$dir/SOURCE"
sub=v$kubernetes-standalone-strict

case ${1:-} in
lint)
	rc=0
	out=$("${KUBECONFORM:-kubeconform}" -strict -summary -kubernetes-version "$kubernetes" \
		-schema-location "$dir/{{ .NormalizedKubernetesVersion }}-standalone{{ .StrictSuffix }}/{{ .ResourceKind }}{{ .KindSuffix }}.json") || rc=$?
	printf '%s\n' "$out"
	if printf '%s\n' "$out" | grep -q 'could not find schema'; then
		echo "chart-lint: no schema file for a kind above. The check never downloads one." >&2
		echo "chart-lint: add it with: make chart-schemas-fetch NAMES=<kind>-<group>-<version>, then commit the file." >&2
		echo "chart-lint: names are lower case, such as ingress-networking-v1. A core kind has no group, such as service-v1." >&2
	fi
	exit "$rc"
	;;
fetch)
	shift
	mkdir -p "$dir/$sub"
	cd "$dir/$sub"
	[ $# -gt 0 ] || set -- $(ls | sed -n 's/\.json$//p')
	[ $# -gt 0 ] || { echo "chart-schemas: no name given and no file held" >&2; exit 2; }
	for name in "$@"; do
		curl -fsSLo "$name.json.tmp" "https://raw.githubusercontent.com/$repository/$commit/$sub/$name.json" || { rm -f "$name.json.tmp"; echo "chart-schemas: no schema $sub/$name.json at $commit" >&2; exit 1; }
		mv "$name.json.tmp" "$name.json"
		echo "chart-schemas: $sub/$name.json"
	done
	;;
*)
	echo "usage: chart-schemas.sh lint | fetch [name...]" >&2
	exit 2
	;;
esac
