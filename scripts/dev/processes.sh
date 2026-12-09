#!/usr/bin/env bash
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
run_dir="$root/.dev/run"
bin_dir="$root/.dev/bin"
log_dir="$root/.dev/logs"
mkdir -p "$run_dir" "$bin_dir" "$log_dir"

valid_pid() {
  local name="$1" pid command
  [[ -f "$run_dir/$name.pid" ]] || return 1
  pid="$(<"$run_dir/$name.pid")"
  [[ "$pid" =~ ^[0-9]+$ ]] || return 1
  command="$(ps -p "$pid" -o command= 2>/dev/null || true)"
  [[ -n "$command" ]] || return 1
  case "$name" in
    api) [[ "$command" == *"$root/.dev/bin/api-server"* || "$command" == *"/exe/api-server"* ]] ;;
    web) [[ "$command" == *"$root/apps/web"* && "$command" == *"vite"* ]] ;;
  esac
}

start() {
  if valid_pid api || valid_pid web; then
    echo "KubePilot development processes are already running; use make dev-status" >&2
    exit 1
  fi
  for port in 15173 18080; do
    if lsof -nP -iTCP:"$port" -sTCP:LISTEN >/dev/null 2>&1; then
      echo "port $port is occupied; refusing to replace its owner" >&2
      lsof -nP -iTCP:"$port" -sTCP:LISTEN >&2
      exit 1
    fi
  done
  (cd "$root" && go build -o "$bin_dir/api-server" ./cmd/api-server)
  cd "$root"
  nohup "$bin_dir/api-server" >"$log_dir/api.log" 2>&1 &
  printf '%s\n' "$!" >"$run_dir/api.pid"
  nohup node "$root/apps/web/node_modules/vite/bin/vite.js" --host 127.0.0.1 --port 15173 >"$log_dir/web.log" 2>&1 &
  printf '%s\n' "$!" >"$run_dir/web.pid"
  for _ in {1..60}; do
    if curl --noproxy '*' -fsS http://127.0.0.1:18080/healthz >/dev/null 2>&1 && curl --noproxy '*' -fsS http://127.0.0.1:15173/ >/dev/null 2>&1; then
      echo "KubePilot API and Web are running"
      return
    fi
    sleep 0.5
  done
  echo "development processes failed to become ready; inspect .dev/logs" >&2
  exit 1
}

stop_one() {
  local name="$1" pid
  if ! valid_pid "$name"; then
    rm -f "$run_dir/$name.pid"
    return
  fi
  pid="$(<"$run_dir/$name.pid")"
  kill "$pid"
  for _ in {1..20}; do
    kill -0 "$pid" 2>/dev/null || break
    sleep 0.25
  done
  kill -0 "$pid" 2>/dev/null && { echo "$name process $pid did not stop" >&2; exit 1; }
  rm -f "$run_dir/$name.pid"
}

adopt() {
  local api_pid="${KUPILOT_API_PID:-}" web_pid="${KUPILOT_WEB_PID:-}"
  [[ "$api_pid" =~ ^[0-9]+$ && "$web_pid" =~ ^[0-9]+$ ]] || { echo "KUPILOT_API_PID and KUPILOT_WEB_PID are required" >&2; exit 2; }
  printf '%s\n' "$api_pid" >"$run_dir/api.pid"
  printf '%s\n' "$web_pid" >"$run_dir/web.pid"
  if ! valid_pid api || ! valid_pid web; then
    rm -f "$run_dir/api.pid" "$run_dir/web.pid"
    echo "refusing to adopt processes that do not match this workspace" >&2
    exit 1
  fi
  echo "adopted KubePilot development processes"
}

case "${1:-status}" in
  start) start ;;
  stop) stop_one web; stop_one api; echo "KubePilot development processes stopped" ;;
  status)
    for name in api web; do
      if valid_pid "$name"; then echo "$name running pid=$(<"$run_dir/$name.pid")"; else echo "$name stopped"; fi
    done
    ;;
  adopt) adopt ;;
  *) echo "usage: $0 <start|stop|status|adopt>" >&2; exit 2 ;;
esac
