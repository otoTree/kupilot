#!/usr/bin/env bash
set -euo pipefail

project="kupilot-dev"
protected_project="kinelyx-infra"
protected_required="${KUPILOT_PROTECTED_REQUIRED:-true}"
context="kind-kupilot-dev"
namespace="kupilot-system"
api_ready_url="${KUPILOT_READY_URL:-http://127.0.0.1:18080/readyz}"
active_container=""
protected_before=""

protected_snapshot() {
  local container id health
  {
    while IFS= read -r container; do
      [[ -n "$container" ]] || continue
      id="$(docker inspect --format '{{.Id}}' "$container")"
      health="$(docker inspect --format '{{.State.Status}} {{if .State.Health}}{{.State.Health.Status}}{{else}}no-healthcheck{{end}}' "$container")"
      printf 'container %s %s\n' "${id:0:12}" "$health"
    done < <(docker ps -a --filter "label=com.docker.compose.project=$protected_project" --format '{{.Names}}' | sort)
    docker network ls --filter "label=com.docker.compose.project=$protected_project" --format 'network {{.ID}} {{.Name}}' | sort
    docker volume ls --filter "label=com.docker.compose.project=$protected_project" --format 'volume {{.Name}}' | sort
  }
}

verify_protected_assets() {
  local current
  current="$(protected_snapshot)"
  if [[ "$current" != "$protected_before" ]]; then
    echo "protected $protected_project assets changed during fault testing" >&2
    diff -u <(printf '%s\n' "$protected_before") <(printf '%s\n' "$current") >&2 || true
    return 1
  fi
}

compose_container() {
  local service="$1" matches
  matches="$(docker ps -a \
    --filter "label=com.docker.compose.project=$project" \
    --filter "label=com.docker.compose.service=$service" \
    --format '{{.Names}}')"
  [[ -n "$matches" ]] || { echo "no $project/$service container found" >&2; return 1; }
  [[ "$(printf '%s\n' "$matches" | wc -l | tr -d ' ')" == "1" ]] || {
    echo "refusing ambiguous $project/$service container selection" >&2
    return 1
  }
  printf '%s\n' "$matches"
}

wait_container_healthy() {
  local container="$1" deadline=$((SECONDS + 90)) state
  while (( SECONDS < deadline )); do
    state="$(docker inspect --format '{{if .State.Health}}{{.State.Health.Status}}{{else}}{{.State.Status}}{{end}}' "$container" 2>/dev/null || true)"
    [[ "$state" == "healthy" || "$state" == "running" ]] && return 0
    sleep 1
  done
  echo "$container did not recover to healthy" >&2
  docker inspect --format '{{json .State}}' "$container" >&2 || true
  return 1
}

wait_api_ready() {
  local deadline=$((SECONDS + 90))
  while (( SECONDS < deadline )); do
    if curl --noproxy '*' --fail --silent --max-time 2 "$api_ready_url" >/dev/null; then
      return 0
    fi
    sleep 1
  done
  echo "API readiness did not recover: $api_ready_url" >&2
  return 1
}

observe_api_not_ready() {
  local deadline=$((SECONDS + 20))
  while (( SECONDS < deadline )); do
    if ! curl --noproxy '*' --fail --silent --max-time 2 "$api_ready_url" >/dev/null; then
      return 0
    fi
    sleep 1
  done
  echo "API readiness never detected the dependency outage" >&2
  return 1
}

recover_active_container() {
  [[ -n "$active_container" ]] || return 0
  if [[ "$(docker inspect --format '{{.State.Running}}' "$active_container" 2>/dev/null || true)" != "true" ]]; then
    docker start "$active_container" >/dev/null || true
  fi
  wait_container_healthy "$active_container" || true
  active_container=""
}

cleanup() {
  local exit_code=$?
  trap - EXIT INT TERM
  recover_active_container
  verify_protected_assets || exit_code=1
  exit "$exit_code"
}
trap cleanup EXIT INT TERM

protected_before="$(protected_snapshot)"
if [[ "$protected_required" == "true" ]]; then
  [[ "$(printf '%s\n' "$protected_before" | grep -cE '^container [0-9a-f]{12} running healthy$')" == "3" ]] || {
    echo "expected exactly three healthy long-running $protected_project containers" >&2
    exit 1
  }
fi
if grep -vE '^(container [0-9a-f]{12} (running healthy|exited no-healthcheck)|network |volume )' <<<"$protected_before" >/dev/null; then
  echo "protected $protected_project baseline is not healthy" >&2
  printf '%s\n' "$protected_before" >&2
  exit 1
fi

wait_api_ready
for service in postgres redis nats minio; do
  active_container="$(compose_container "$service")"
  wait_container_healthy "$active_container"
  echo "FAULT-DEPENDENCY: stopping $project/$service"
  docker stop --time 1 "$active_container" >/dev/null
  observe_api_not_ready
  docker start "$active_container" >/dev/null
  wait_container_healthy "$active_container"
  active_container=""
  wait_api_ready
  verify_protected_assets
  echo "FAULT-DEPENDENCY: $service recovered"
done

for deployment in kupilot-api kupilot-web kupilot-worker kupilot-scheduler kupilot-provisioner kupilot-agent-hub; do
  selector="app=$deployment"
  old_uid="$(kubectl --context "$context" -n "$namespace" get pod -l "$selector" -o jsonpath='{.items[0].metadata.uid}')"
  [[ -n "$old_uid" ]] || { echo "no Pod found for deployment/$deployment" >&2; exit 1; }
  echo "FAULT-KIND-POD: deleting deployment/$deployment Pod"
  kubectl --context "$context" -n "$namespace" delete pod -l "$selector" --wait=false >/dev/null
  kubectl --context "$context" -n "$namespace" rollout status "deployment/$deployment" --timeout=120s >/dev/null
  kubectl --context "$context" -n "$namespace" wait --for=condition=Ready pod -l "$selector" --timeout=120s >/dev/null
  new_uid="$(kubectl --context "$context" -n "$namespace" get pod -l "$selector" -o jsonpath='{.items[0].metadata.uid}')"
  restarts="$(kubectl --context "$context" -n "$namespace" get pod -l "$selector" -o jsonpath='{.items[0].status.containerStatuses[0].restartCount}')"
  [[ -n "$new_uid" && "$new_uid" != "$old_uid" ]] || { echo "deployment/$deployment did not replace its Pod" >&2; exit 1; }
  [[ "$restarts" == "0" ]] || { echo "replacement Pod for deployment/$deployment restarted $restarts times" >&2; exit 1; }
  wait_api_ready
  verify_protected_assets
  echo "FAULT-KIND-POD: $deployment recovered"
done

scripts/dev/e2e-kind.sh
verify_protected_assets
echo "KubePilot WP-12 fault matrix passed"
