#!/bin/sh
set -eu
shard=${1:?usage: test-shard.sh K/N package...}
shift
k=${shard%/*}
n=${shard#*/}
case "$k$n" in *[!0-9]* | "") echo "test-shard: $shard is not K/N" >&2; exit 2 ;; esac
if [ "$k" -lt 1 ] || [ "$k" -gt "$n" ]; then echo "test-shard: $shard is out of range" >&2; exit 2; fi
listed=$(go test -list '^Test' "$@")
echo "$listed" | grep '^Test' | sort -u | while read -r name; do
	sum=$(printf '%s' "$name" | cksum | cut -d' ' -f1)
	if [ $((sum % n + 1)) -eq "$k" ]; then echo "$name"; fi
done
