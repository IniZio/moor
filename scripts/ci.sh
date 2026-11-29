#!/bin/sh
set -u
root=$(cd "$(dirname "$0")/.." && pwd)
log=$(mktemp "${TMPDIR:-/tmp}/moor-ci.XXXXXX")
(
	"${MAKE:-make}" -C "$root" --no-print-directory -k -j"${CI_JOBS:-4}" --output-sync=target "$@" 2>&1
	echo $? >"$log.status"
) | tee "$log"
status=$(cat "$log.status")
rm -f "$log.status"
if [ "$status" -eq 0 ]; then
	rm -f "$log"
	exit 0
fi
{
	echo
	echo "ci: failed, the full log is $log. What failed:"
	sh "$root/scripts/fail-blocks.sh" "$log"
} >&2
exit "$status"
