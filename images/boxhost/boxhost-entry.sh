#!/bin/sh
set -eu
dockerd --add-runtime rl=/usr/local/bin/runc-rl --default-runtime rl \
	--data-root /var/lib/docker -H unix:///var/run/docker.sock -H tcp://127.0.0.1:2375 "$@" &
pid=$!
trap 'kill $pid; wait $pid' TERM INT
i=0
until docker info >/dev/null 2>&1; do
	kill -0 "$pid" 2>/dev/null || { echo "boxhost: dockerd exited before it answered" >&2; exit 1; }
	[ $i -lt 60 ] || { echo "boxhost: dockerd did not answer in 60s" >&2; kill "$pid"; exit 1; }
	i=$((i + 1)); sleep 1
done
wait "$pid"
