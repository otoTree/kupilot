#!/usr/bin/env bash
set -euo pipefail

project="${COMPOSE_PROJECT:-kupilot-dev}"
if [[ "$project" != "kupilot-dev" ]]; then
  echo "refusing reset for unexpected project: $project" >&2
  exit 1
fi

read -r -p "Type kupilot-dev to delete only KubePilot development data: " confirmation
if [[ "$confirmation" != "kupilot-dev" ]]; then
  echo "reset cancelled"
  exit 1
fi

docker compose -p "$project" --env-file "${ENV_FILE:-.env.example}" -f "${COMPOSE_FILE:-deploy/dev/compose.yml}" down --remove-orphans

for volume in kupilot-dev-postgres-data kupilot-dev-redis-data kupilot-dev-nats-data kupilot-dev-minio-data; do
  docker volume inspect "$volume" >/dev/null 2>&1 && docker volume rm "$volume"
done

docker network inspect kupilot-dev-net >/dev/null 2>&1 && docker network rm kupilot-dev-net || true
echo "KubePilot development data reset complete"

