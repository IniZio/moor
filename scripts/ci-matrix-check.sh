#!/bin/sh
set -eu
here=$(cd "$(dirname "$0")" && pwd)
file=${1:-.github/workflows/ci.yaml}
status=0
full_list() {
	got=$(printf '%s' "$1" | tr -d '" ' | tr ',' '\n' | sort | paste -sd' ')
	n=$(printf '%s' "$1" | tr -d '" ' | tr ',' '\n' | head -n 1 | sed 's|.*/||')
	case "$n" in "" | *[!0-9]*) echo "ci-matrix-check: shard list [$1] is not K/N parts" >&2; status=1; return ;; esac
	want=$(i=1; while [ "$i" -le "$n" ]; do echo "$i/$n"; i=$((i + 1)); done | sort | paste -sd' ')
	if [ "$got" != "$want" ]; then
		echo "ci-matrix-check: shard list [$1] must hold every part 1/$n to $n/$n once, so no test is left to no job" >&2
		status=1
	fi
}
shards=$(sed -n 's/^ *shard: \[\(.*\)\] *$/\1/p' "$file")
[ -n "$shards" ] || { echo "ci-matrix-check: $file has no shard matrix" >&2; exit 1; }
while IFS= read -r list; do
	full_list "$list"
done <<EOF
$shards
EOF
parts=$(sed -n 's/^ *part: \[\(.*\)\] *$/\1/p' "$file" | tr -d ' ')
if [ "$parts" != "heavy,light" ]; then
	echo "ci-matrix-check: the ci-unit part list must be [heavy, light], it is [$parts]" >&2
	status=1
fi
full_list "$(sh "$here/docker-scope.sh" --shards both | tr -d '[]')"
if ! grep -qF 'shard: ${{ fromJSON(needs.docker-scope.outputs.shards) }}' "$file"; then
	echo "ci-matrix-check: the Docker shard matrix of $file must be the list docker-scope.sh prints, shard: \${{ fromJSON(needs.docker-scope.outputs.shards) }}" >&2
	status=1
fi
exit "$status"
