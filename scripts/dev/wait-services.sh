#!/usr/bin/env bash
set -euo pipefail

services=(postgres redis nats minio)
deadline=$((SECONDS + 90))
while (( SECONDS < deadline )); do
  all_ready=1
  for service in "${services[@]}"; do
    status="$(docker inspect --format '{{if .State.Health}}{{.State.Health.Status}}{{else}}{{.State.Status}}{{end}}' "kupilot-dev-$service-1" 2>/dev/null || true)"
    if [[ "$status" != "healthy" ]]; then
      all_ready=0
    fi
  done
  if [[ "$all_ready" -eq 1 ]]; then
    echo "development dependencies are healthy"
    exit 0
  fi
  sleep 2
done

docker compose -p kupilot-dev -f deploy/dev/compose.yml ps >&2
echo "development dependencies did not become healthy" >&2
exit 1

