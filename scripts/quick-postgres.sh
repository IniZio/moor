#!/bin/sh
set -eu
name=${MOOR_QUICK_PG_NAME:-moor-test-pg}
port=${MOOR_QUICK_PG_PORT:-55432}
dsn="postgres://postgres:moor@127.0.0.1:$port/moor?sslmode=disable"
cores="$(nproc 2>/dev/null || getconf _NPROCESSORS_ONLN 2>/dev/null || echo 4)"

running() { [ "$(docker inspect -f '{{.State.Running}}' "$name" 2>/dev/null || true)" = true ]; }
exists() { docker inspect "$name" >/dev/null 2>&1; }

if ! running; then
	if exists; then
		docker start "$name" >/dev/null
	else
		docker run -d --name "$name" --restart unless-stopped -e POSTGRES_PASSWORD=moor -e POSTGRES_HOST_AUTH_METHOD=trust -e POSTGRES_DB=moor \
			-p "127.0.0.1:$port:5432" --tmpfs /var/lib/postgresql/data postgres:17 -c fsync=off -c max_connections=$((100 + 25 * cores)) >/dev/null 2>&1 || exists || {
			echo "quick-postgres: could not start $name on port $port, is the port taken?" >&2
			exit 1
		}
	fi
fi
bound=$(docker port "$name" 5432/tcp | head -n 1 | sed 's/.*://')
if [ "$bound" != "$port" ]; then
	echo "quick-postgres: $name listens on port $bound, not $port: remove it with docker rm -f $name, or set MOOR_QUICK_PG_PORT=$bound" >&2
	exit 1
fi
for _ in $(seq 1 60); do
	if docker exec "$name" pg_isready -h 127.0.0.1 -U postgres -d moor >/dev/null 2>&1; then
		echo "$dsn"
		exit 0
	fi
	sleep 1
done
echo "quick-postgres: $name did not become ready" >&2
docker logs "$name" >&2
exit 1
