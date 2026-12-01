#!/usr/bin/env bash
set -euo pipefail
: "${1:?usage: run.sh WORKDIR [small,medium,large] [runs]; leaves results.json, summary.md and forge.log in WORKDIR/out}"
WD=$(realpath -m "$1"); ONLY=${2:-small,medium,large}; RUNS=${3:-3}
HERE=$(cd "$(dirname "$0")" && pwd); ROOT=$(cd "$HERE/../.." && pwd)
P=gcbench-$(od -An -N3 -tx1 /dev/urandom | tr -d ' \n')
TAG=${MOOR_IMAGE_TAG:-t$(printf '%s' "$ROOT" | sha256sum | cut -c1-12)}
cleanup() {
	docker rm -f "$P-forge" >/dev/null 2>&1 || true
	docker image rm "$P-forge:1" >/dev/null 2>&1 || true
	ids=$(docker ps -aq --filter "name=$P"); if [ -n "$ids" ]; then docker rm -f $ids >/dev/null; fi
	for kind in volume network; do ids=$(docker $kind ls -q --filter "name=$P"); if [ -n "$ids" ]; then echo "removing leftover $kind: $ids" >&2; docker $kind rm $ids >/dev/null || true; fi; done
	if [ -f "$WD/log/git.log" ]; then cp "$WD/log/git.log" "$WD/out/forge.log"; fi
	docker run --rm -v "$WD:/w" alpine:3.22 rm -rf /w/log >/dev/null 2>&1 || true
}
trap cleanup EXIT
make -s -C "$ROOT" images IMAGE_TAG="$TAG"
rm -rf "$WD/src" "$WD/out"
mkdir -p "$WD/src/example-org" "$WD/log" "$WD/out"
chmod 777 "$WD/log"; touch "$WD/log/git.log"; chmod 666 "$WD/log/git.log"
docker build -q -t "$P-forge:1" "$HERE/rig" >/dev/null
GW=$(docker network inspect bridge -f '{{(index .IPAM.Config 0).Gateway}}')
docker run -d --name "$P-forge" -p "$GW::80" -p "$GW::81" -v "$WD/src:/srv/git:ro" -v "$WD/log:/var/log/nginx" "$P-forge:1" >/dev/null
SLOW=$(docker port "$P-forge" 80/tcp | head -n1); FAST=$(docker port "$P-forge" 81/tcp | head -n1)
cd "$ROOT"
go run ./scripts/gitcache-bench -gw "$GW" -slow "$SLOW" -fast "$FAST" -log "$WD/log/git.log" -src "$WD/src" \
	-gen "$HERE/genrepo.py" -tag "$TAG" -prefix "$P" -out "$WD/out/results.json" -only "$ONLY" -runs "$RUNS" ${BENCH_FLAGS:-} | tee "$WD/out/summary.md"
