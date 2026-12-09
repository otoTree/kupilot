#!/usr/bin/env bash
set -euo pipefail

target="${1:-status}"
project="kupilot-dev"

case "$target" in
  status)
    docker ps --filter "label=com.docker.compose.project=$project" --format '{{.Names}} {{.Status}}'
    kubectl --context kind-kupilot-dev -n kupilot-system get pods 2>/dev/null || true
    ;;
  postgres|redis|nats|minio)
    container="$(docker ps --filter "label=com.docker.compose.project=$project" --filter "label=com.docker.compose.service=$target" --format '{{.Names}}')"
    [[ -n "$container" ]] || { echo "no running $project/$target container" >&2; exit 1; }
    [[ "$(printf '%s\n' "$container" | wc -l | tr -d ' ')" == "1" ]] || { echo "refusing ambiguous container selection" >&2; exit 1; }
    docker restart "$container" >/dev/null
    echo "restarted $container"
    ;;
  api|agent-hub)
    kubectl --context kind-kupilot-dev get namespace kupilot-system >/dev/null
    kubectl --context kind-kupilot-dev -n kupilot-system delete pod -l "app=kupilot-$target" --wait=false
    ;;
  *)
    echo "usage: $0 <status|postgres|redis|nats|minio|api|agent-hub>" >&2
    exit 2
    ;;
esac
