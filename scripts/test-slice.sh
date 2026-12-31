#!/bin/sh
set -eu
usage() {
	echo "usage: test-slice.sh K/N package... prints the -run pattern of part K of N of the packages' tests" >&2
	echo "       test-slice.sh --check N package... proves the N parts are disjoint and whole" >&2
	echo "       TEST_SLICE_LIST=file also writes the names of part K there, one per line" >&2
	exit 2
}
[ $# -ge 2 ] || usage
check=
if [ "$1" = --check ]; then
	check=1
	n=$2
	k=0
else
	k=${1%/*}
	n=${1#*/}
fi
shift
case "$k$n" in *[!0-9]* | "") usage ;; esac
if [ "$n" -lt 1 ] || { [ -z "$check" ] && { [ "$k" -lt 1 ] || [ "$k" -gt "$n" ]; }; }; then echo "test-slice: part $k/$n is out of range" >&2; exit 2; fi
if [ -n "$check" ]; then shift; fi

race=-race
[ "${RACE:-1}" != 0 ] || race=

list_names() {
	for pkg in "$@"; do
		# shellcheck disable=SC2086
		out=$(go test $race -list "$listed" "$pkg") || { printf '%s\n' "$out" >&2; echo "test-slice: go test -list failed for $pkg" >&2; exit 1; }
		printf '%s\n' "$out" | grep -E '^(Test|Example|Fuzz)' || true
	done | sort -u
}

listed=.
all=$(list_names "$@")
[ -n "$all" ] || { echo "test-slice: $* hold no test" >&2; exit 1; }
total=$(printf '%s\n' "$all" | wc -l)

# A name goes to the part its djb2 hash picks, in every package, so a name in two packages is in one part.
parts=$(printf '%s\n' "$all" | awk -v n="$n" '
	BEGIN { for (i = 0; i < 256; i++) ord[sprintf("%c", i)] = i }
	{ h = 5381; for (i = 1; i <= length($0); i++) h = (h * 33 + ord[substr($0, i, 1)]) % 4294967296; print (h % n) + 1, $0 }')
part() { printf '%s\n' "$parts" | awk -v k="$1" '$1 == k { print $2 }'; }
pattern_of() { printf '^(%s)$' "$(part "$1" | paste -sd'|')"; }

sum=0
i=1
while [ "$i" -le "$n" ]; do
	size=$(part "$i" | grep -c . || true)
	if [ "$size" -eq 0 ]; then echo "test-slice: part $i/$n holds none of the $total tests of $*" >&2; exit 1; fi
	sum=$((sum + size))
	i=$((i + 1))
done
if [ "$sum" -ne "$total" ]; then echo "test-slice: the $n parts hold $sum tests, $* have $total" >&2; exit 1; fi

if [ -n "$check" ]; then
	seen=${TMPDIR:-/tmp}/test-slice.$$
	: >"$seen"
	trap 'rm -f "$seen"' EXIT
	i=1
	while [ "$i" -le "$n" ]; do
		listed=$(pattern_of "$i")
		selected=$(list_names "$@")
		if [ "$selected" != "$(part "$i" | sort -u)" ]; then echo "test-slice: -run for part $i/$n does not select exactly its tests" >&2; exit 1; fi
		printf '%s\n' "$selected" >>"$seen"
		echo "test-slice: part $i/$n holds $(printf '%s\n' "$selected" | wc -l) of $total tests" >&2
		i=$((i + 1))
	done
	if [ "$(wc -l <"$seen")" -ne "$total" ] || [ "$(sort -u "$seen" | wc -l)" -ne "$total" ]; then
		echo "test-slice: the parts overlap or miss a test of $*" >&2
		exit 1
	fi
	echo "test-slice: the $n parts hold the $total tests of $*, each in exactly one" >&2
	exit 0
fi

echo "test-slice: part $k/$n holds $(part "$k" | wc -l) of the $total tests of $*" >&2
if [ -n "${TEST_SLICE_LIST:-}" ]; then part "$k" >"$TEST_SLICE_LIST"; fi
pattern_of "$k"
echo
