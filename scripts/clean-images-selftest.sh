#!/bin/sh
# Drives make clean-images with a stub docker: only moor-fresh- images of other tags that no container uses are listed, and removed unless DRY=1.
set -eu
here=$(cd "$(dirname "$0")/.." && pwd)
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
cat >"$dir/docker" <<'EOF'
#!/bin/sh
case $1 in
ps) echo c1 ;;
inspect) echo sha256:used ;;
images) printf '%s\n' sha256:a=moor-fresh-box:dev sha256:b=moor-fresh-box:old sha256:used=moor-fresh-desk:old sha256:c=moor-warm:old sha256:d=ghcr.io/x/moor-fresh-box:old ;;
rmi) echo "$2" >>"$RMI_LOG" ;;
esac
EOF
chmod +x "$dir/docker"
run() { (cd "$here" && PATH="$dir:$PATH" RMI_LOG="$dir/rmi" MOOR_HOST_NICE=0 make --no-print-directory clean-images "$@" 2>&1); }
fail=0
check() { if [ "$2" = "$3" ]; then echo "ok   clean-images: $1"; else echo "FAIL clean-images: $1: got '$2'"; fail=1; fi; }
check "DRY=1 lists the stale image and the count" "$(run DRY=1)" "would remove moor-fresh-box:old
clean-images: 1 image(s) would be removed"
check "DRY=1 removes nothing" "$(cat "$dir/rmi" 2>/dev/null || true)" ""
check "removes the stale image only" "$(run)" "removed moor-fresh-box:old
clean-images: 1 image(s) removed"
check "docker rmi got that one name" "$(cat "$dir/rmi")" "moor-fresh-box:old"
exit $fail
