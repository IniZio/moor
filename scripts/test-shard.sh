#!/bin/sh
set -eu
shard=${1:?usage: test-shard.sh K/N package... | test-shard.sh K/N --holds TestName}
shift
k=${shard%/*}
n=${shard#*/}
case "$k$n" in *[!0-9]* | "") echo "test-shard: $shard is not K/N" >&2; exit 2 ;; esac
if [ "$k" -lt 1 ] || [ "$k" -gt "$n" ]; then echo "test-shard: $shard is out of range" >&2; exit 2; fi
solo=" TestBoxPhone "
holds() {
	case "$solo" in *" $1 "*) [ "$k" -eq "$n" ]; return ;; esac
	if [ "$n" -eq 1 ]; then return 0; fi
	sum=$(printf '%s' "$1" | cksum | cut -d' ' -f1)
	[ $((sum % (n - 1) + 1)) -eq "$k" ]
}
if [ "$1" = --holds ]; then
	if holds "${2:?usage: test-shard.sh K/N --holds TestName}"; then exit 0; fi
	exit 1
fi
listed=$(go test -list '^Test' "$@")
echo "$listed" | grep '^Test' | sort -u | while read -r name; do
	if holds "$name"; then echo "$name"; fi
done
