#!/bin/sh
set -eu
root=$(cd "$(dirname "$0")/.." && pwd)
repo=${REPO:-IniZio/moor}
env=${CD_ENV:-release}
dir=$(mktemp -d)
trap 'shred -u "$dir/key.pem" 2>/dev/null || true; rm -rf "$dir"' EXIT
umask 077
openssl genpkey -algorithm ed25519 -out "$dir/key.pem"
openssl pkey -in "$dir/key.pem" -pubout -outform DER | tail -c 32 | base64 >"$dir/release-key.pub"
gh secret set RUNNER_SIGNING_KEY --env "$env" --repo "$repo" <"$dir/key.pem"
cp "$dir/release-key.pub" "$root/internal/runnerrelease/release-key.pub"
echo "new-release-key: RUNNER_SIGNING_KEY set in $repo environment $env; public key in internal/runnerrelease/release-key.pub"
