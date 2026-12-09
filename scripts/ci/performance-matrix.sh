#!/usr/bin/env bash
set -euo pipefail

export NO_PROXY="127.0.0.1,localhost,::1"
export no_proxy="$NO_PROXY"
api="${KUPILOT_PERF_API:-http://127.0.0.1:18080/api/v1}"
postgres_container=""
write_prefix=""

cleanup_writes() {
  [[ -n "$write_prefix" && -n "$postgres_container" ]] || return 0
  docker exec "$postgres_container" psql -U kupilot_dev -d kupilot_dev -v ON_ERROR_STOP=1 -c "BEGIN; DELETE FROM audit_events WHERE resource_id IN (SELECT id FROM projects WHERE slug LIKE '$write_prefix%'); DELETE FROM outbox_events WHERE aggregate_id IN (SELECT id FROM projects WHERE slug LIKE '$write_prefix%'); DELETE FROM idempotency_records WHERE idempotency_key LIKE '$write_prefix%'; DELETE FROM projects WHERE slug LIKE '$write_prefix%'; COMMIT;" >/dev/null
}
trap cleanup_writes EXIT

run_http_case() {
  local label="$1" url="$2" requests="$3" concurrency="$4" threshold_ms="$5" output failures p95_ms
  output="$(mktemp)"
  for _ in $(seq 1 "$requests"); do
    printf '%s\n' "$url"
  done | xargs -P "$concurrency" -n 1 sh -c 'curl --noproxy "*" --silent --output /dev/null --write-out "%{http_code} %{time_total}\n" --max-time 5 "$1"' _ >>"$output"
  failures="$(awk '$1 != 200 {count++} END {print count+0}' "$output")"
  [[ "$failures" == "0" ]] || { echo "$label returned $failures failed responses" >&2; rm -f "$output"; return 1; }
  p95_ms="$(awk '{print $2}' "$output" | sort -n | awk -v rank="$(( (requests * 95 + 99) / 100 ))" 'NR == rank {printf "%.0f", $1*1000}')"
  rm -f "$output"
  [[ -n "$p95_ms" && "$p95_ms" -le "$threshold_ms" ]] || { echo "$label P95 ${p95_ms:-unknown}ms exceeds ${threshold_ms}ms" >&2; return 1; }
  echo "$label P95=${p95_ms}ms requests=$requests concurrency=$concurrency"
}

curl --noproxy '*' --fail --silent --max-time 5 "${api%/api/v1}/readyz" >/dev/null
echo "PERF-HTTP: tenant query and audit query"
run_http_case projects "$api/projects" 200 20 500
run_http_case audit "$api/audit-events?limit=100" 200 20 500

echo "PERF-WRITE: audited and idempotent project admission"
postgres_container="$(docker ps --filter 'label=com.docker.compose.project=kupilot-dev' --filter 'label=com.docker.compose.service=postgres' --format '{{.Names}}')"
[[ -n "$postgres_container" && "$(printf '%s\n' "$postgres_container" | wc -l | tr -d ' ')" == "1" ]] || { echo "expected exactly one kupilot-dev PostgreSQL container" >&2; exit 1; }
write_prefix="perf-write-$(date +%s)-$$-"
write_output="$(mktemp)"
for index in $(seq 1 100); do printf '%s\n' "$index"; done | xargs -P 20 -n 1 sh -c 'curl --noproxy "*" --silent --output /dev/null --write-out "%{http_code} %{time_total}\n" --max-time 5 -X POST "$1/projects" -H "Content-Type: application/json" -H "Idempotency-Key: $2$3" --data "{\"name\":\"Performance $3\",\"slug\":\"$2$3\"}"' _ "$api" "$write_prefix" >>"$write_output"
write_failures="$(awk '$1 != 201 {count++} END {print count+0}' "$write_output")"
write_p95_ms="$(awk '{print $2}' "$write_output" | sort -n | awk 'NR == 95 {printf "%.0f", $1*1000}')"
rm -f "$write_output"
[[ "$write_failures" == "0" ]] || { echo "write API returned $write_failures failed responses" >&2; exit 1; }
[[ -n "$write_p95_ms" && "$write_p95_ms" -le 800 ]] || { echo "write API P95 ${write_p95_ms:-unknown}ms exceeds 800ms" >&2; exit 1; }
echo "projects-write P95=${write_p95_ms}ms requests=100 concurrency=20"
cleanup_writes
write_prefix=""

echo "PERF-AGENT: 100 streams and durable heartbeats"
echo "PERF-RESOURCE: 5000-resource full snapshot"
go test -tags=performance ./tests/performance -count=1 -v

echo "KubePilot WP-12 performance matrix passed"
