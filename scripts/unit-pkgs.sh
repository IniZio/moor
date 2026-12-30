#!/bin/sh
set -eu
usage() { echo "usage: unit-pkgs.sh [heavy|light] [heavy package...] prints the unit-test packages: all of them, or the named heavy ones, or the rest" >&2; exit 2; }
part=${1:-}
[ $# -eq 0 ] || shift
all=$(go list ./... | grep -Ev '/cmd/portal$|/internal/adapter/store(/|$)')
case "$part" in
"") printf '%s\n' "$all"; exit 0 ;;
heavy | light) ;;
*) usage ;;
esac
[ $# -gt 0 ] || usage
heavy=$(go list "$@")
for pkg in $heavy; do
	printf '%s\n' "$all" | grep -qxF "$pkg" || { echo "unit-pkgs: $pkg is not a unit-test package" >&2; exit 1; }
done
if [ "$part" = heavy ]; then
	printf '%s\n' "$heavy"
	exit 0
fi
named=$(mktemp "${TMPDIR:-/tmp}/moor-unit-pkgs.XXXXXX")
trap 'rm -f "$named"' EXIT
printf '%s\n' "$heavy" >"$named"
light=$(printf '%s\n' "$all" | grep -vxFf "$named" || true)
[ -n "$light" ] || { echo "unit-pkgs: the heavy packages are every unit-test package, the light part would be empty" >&2; exit 1; }
printf '%s\n' "$light"
