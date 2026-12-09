#!/usr/bin/env bash
set -euo pipefail

database_url="${DATABASE_URL:-postgres://kupilot_dev:kupilot_dev_only@127.0.0.1:15432/kupilot_dev?sslmode=disable}"
admin_url="${POSTGRES_ADMIN_URL:-postgres://kupilot_dev:kupilot_dev_only@127.0.0.1:15432/postgres?sslmode=disable}"
restore_db="kupilot_restore_verify_${RANDOM}_${RANDOM}"
work_dir="$(mktemp -d)"

if ! command -v pg_dump >/dev/null 2>&1 || ! command -v pg_restore >/dev/null 2>&1 || ! command -v psql >/dev/null 2>&1; then
  container="$(docker ps --filter 'label=com.docker.compose.project=kupilot-dev' --filter 'label=com.docker.compose.service=postgres' --format '{{.Names}}' | head -n1)"
  [[ -n "$container" ]] || { echo "PostgreSQL client tools are missing and the kupilot-dev PostgreSQL container is not running" >&2; exit 1; }
  dump="/tmp/$restore_db.dump"
  docker exec "$container" pg_dump -U kupilot_dev -d kupilot_dev --format=custom --file "$dump"
  docker exec "$container" pg_restore --list "$dump" >/dev/null
  docker exec "$container" createdb -U kupilot_dev "$restore_db"
  docker exec "$container" pg_restore -U kupilot_dev --no-owner --dbname "$restore_db" "$dump"
  version="$(docker exec "$container" psql -U kupilot_dev -d "$restore_db" -Atc 'SELECT COALESCE(max(version),0) FROM kupilot_schema_migrations')"
  docker exec "$container" dropdb -U kupilot_dev --force "$restore_db"
  docker exec "$container" rm "$dump"
  [[ "$version" -ge 15 ]] || { echo "restored schema version is $version, expected at least 15" >&2; exit 1; }
  echo "backup restore verification passed: schema_version=$version"
  exit 0
fi
cleanup() {
  psql "$admin_url" -v ON_ERROR_STOP=1 -c "DROP DATABASE IF EXISTS \"$restore_db\" WITH (FORCE)" >/dev/null 2>&1 || true
  rm -rf "$work_dir"
}
trap cleanup EXIT

pg_dump --format=custom --file "$work_dir/kupilot.dump" "$database_url"
pg_restore --list "$work_dir/kupilot.dump" >/dev/null
psql "$admin_url" -v ON_ERROR_STOP=1 -c "CREATE DATABASE \"$restore_db\"" >/dev/null
restore_url="${admin_url%%/postgres?*}/$restore_db?sslmode=disable"
pg_restore --no-owner --dbname "$restore_url" "$work_dir/kupilot.dump"
version="$(psql "$restore_url" -Atc 'SELECT COALESCE(max(version),0) FROM kupilot_schema_migrations')"
[[ "$version" -ge 15 ]] || { echo "restored schema version is $version, expected at least 15" >&2; exit 1; }
echo "backup restore verification passed: schema_version=$version"
