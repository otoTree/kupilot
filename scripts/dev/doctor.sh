#!/usr/bin/env bash
set -euo pipefail

project="${COMPOSE_PROJECT:-kupilot-dev}"
required=(docker go node pnpm kubectl kind buf openssl)
optional=(helm golangci-lint goose terraform ansible)
ports=(15173 15432 16379 14222 18222 18080 18081 18443 19010 19011 14317 14318 19090 13000 16443)

failed=0
for tool in "${required[@]}"; do
  if ! command -v "$tool" >/dev/null 2>&1; then
    echo "missing required tool: $tool" >&2
    failed=1
  fi
done

for tool in "${optional[@]}"; do
  command -v "$tool" >/dev/null 2>&1 || echo "warning: optional tool not installed: $tool"
done

docker info >/dev/null 2>&1 || { echo "Docker Desktop is not running" >&2; exit 1; }

own_ports="$(docker ps --filter "label=com.docker.compose.project=$project" --format '{{.Ports}}' | tr '\n' ' ')"
kind_ports="$(docker ps --filter "name=kupilot-dev-control-plane" --format '{{.Ports}}' | tr '\n' ' ')"
run_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)/.dev/run"
for port in "${ports[@]}"; do
  if lsof -nP -iTCP:"$port" -sTCP:LISTEN >/dev/null 2>&1; then
    if [[ "$own_ports" == *":$port->"* || "$kind_ports" == *":$port->"* ]]; then
      continue
    fi
    listener_pid="$(lsof -nP -t -iTCP:"$port" -sTCP:LISTEN 2>/dev/null | head -n1 || true)"
    if [[ "$port" == "15173" && -f "$run_dir/web.pid" && "$listener_pid" == "$(<"$run_dir/web.pid")" ]] ||
       [[ "$port" == "18080" && -f "$run_dir/api.pid" && "$listener_pid" == "$(<"$run_dir/api.pid")" ]]; then
      continue
    fi
    echo "port $port is occupied; KubePilot will not stop or replace the owner:" >&2
    lsof -nP -iTCP:"$port" -sTCP:LISTEN >&2 || true
    failed=1
  fi
done

if [[ "$failed" -ne 0 ]]; then
  exit 1
fi

echo "doctor passed: project=$project, Docker assets are isolated"
