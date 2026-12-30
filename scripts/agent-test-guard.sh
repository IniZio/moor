#!/bin/sh
set -eu
here=$(cd "$(dirname "$0")" && pwd)
. "$here/agent-guard-lib.sh"
if [ $# -gt 0 ]; then input=$*; else input=$(cat); fi
verdict=$(MOOR_GUARD_INPUT="$input" awk -f "$here/agent-test-guard.awk")
[ -n "$verdict" ] || exit 0
IFS='	' read -r kind arg weak <<EOF
$verdict
EOF
instead="make test-changed tests what you changed, or go test -run TestName ./your/package"
case "$kind" in
make) moor_refuse_make "$arg" "$weak"; exit 2 ;;
go-whole) what="go test over every package would run the whole suite" ;;
go-many) what="go test over $arg packages with -count=1 or -race would run most of the suite" ;;
go-docker) what="go test of the Docker packages with a docker or realrun tag would run all the Docker tests"; instead="make test-docker RUN='TestName' runs the Docker tests you name" ;;
esac
if [ -n "$weak" ]; then what="WHOLE='$weak' is not a reason in words, so $what"; fi
moor_refuse "$what" "$instead"
exit 2
