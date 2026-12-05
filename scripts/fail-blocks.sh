#!/bin/sh
set -eu
echo ">>> what failed in $*"
awk '
/^>>> what failed in / { passing++ }
passing { print; if (/^<<< what failed$/) passing--; next }
/^=== (RUN|CONT|NAME) / { cur = $3; next }
/^=== PAUSE / { next }
/^(PASS|FAIL)$/ { cur = ""; next }
/^(ok|FAIL)[ \t]+[^ \t]+[ \t]/ {
	cur = ""
	if (/^FAIL/ && pre != "") printf "\n%s", pre
	pre = ""; npre = 0
	if (/^ok/) next
}
/^ *--- FAIL: / {
	name = $3
	print ""
	if (name in buf) printf "%s", buf[name]
	print
	infail = 1
	next
}
infail && /^ / { print; next }
{ infail = 0 }
/^WARNING: DATA RACE/ { race = 1; print "=================="; }
race { print; if (/^==================/) race = 0; next }
/^panic: / { panicking = 1; print "" }
panicking { print; if (/^(FAIL|ok) /) panicking = 0; next }
/^FAIL[ \t]/ || /^[^ ]+\.go:[0-9]+:[0-9]+: / || /^make(\[[0-9]+\])?: \*\*\* / { print; next }
cur != "" && n[cur]++ < 300 { buf[cur] = buf[cur] $0 "\n" }
cur == "" && npre++ < 300 { pre = pre $0 "\n" }
' "$@"
echo "<<< what failed"
