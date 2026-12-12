#!/usr/bin/env bash
set -euo pipefail

if ! docker compose -f docker-compose.dev.yml up --wait --wait-timeout 90; then
    docker compose -f docker-compose.dev.yml logs --tail 20 backend >&2 || true
    exit 1
fi
docker compose -f docker-compose.dev.yml watch --no-up &
watch_pid=$!
trap 'kill "$watch_pid" 2>/dev/null || true' EXIT

pnpm --dir frontend dev
