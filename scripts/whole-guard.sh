#!/bin/sh
# whole-guard.sh [--nested] TARGET [NARROWING] refuses a whole-suite make target to an agent, before the target takes a host slot. NARROWING is the value of the variable that narrows the target (RUN, SHARD, UNIT_PART, STORE_SHARD), empty when it is not set. --nested is a make started by another make, which the person or the WHOLE reason that started the outer one already passed.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
. "$here/agent-guard-lib.sh"
nested=
if [ "${1:-}" = --nested ]; then
	nested=1
	shift
fi
target=${1:?usage: whole-guard.sh [--nested] TARGET [NARROWING]}
narrowing=${2:-}
[ -z "$nested" ] || exit 0
moor_is_agent || exit 0
case "$narrowing" in *[![:space:]]*) exit 0 ;; esac
if moor_whole_ok "${WHOLE:-}"; then
	echo "WHOLE: $WHOLE" >&2
	exit 0
fi
moor_refuse_make "$target" "${WHOLE:-}"
exit 2
