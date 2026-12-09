#!/usr/bin/env bash
set -euo pipefail

project="kupilot-dev"
context="kind-kupilot-dev"
namespace="kupilot-system"
release="kupilot-dev"
temporary_database="kupilot_upgrade_$(date +%s)_$$"
database_prefix="${KUPILOT_UPGRADE_DATABASE_URL_PREFIX:-postgres://kupilot_dev:kupilot_dev_only@127.0.0.1:15432/}"
upgrade_database_url="${database_prefix}${temporary_database}?sslmode=disable"
admin_database_url="${POSTGRES_ADMIN_URL:-postgres://kupilot_dev:kupilot_dev_only@127.0.0.1:15432/postgres?sslmode=disable}"
temporary_directory="$(mktemp -d)"
n_directory="$temporary_directory/n"
n_plus_one_directory="$temporary_directory/n-plus-one"
migrator_binary="$temporary_directory/kupilot-migrator"
postgres_container=""
database_created=0
helm_changed=0
original_revision=""
original_worker_interval=""

[[ "$temporary_database" =~ ^kupilot_upgrade_[0-9]+_[0-9]+$ ]] || { echo "unsafe temporary database name" >&2; exit 1; }

find_postgres() {
  local matches
  matches="$(docker ps --filter "label=com.docker.compose.project=$project" --filter 'label=com.docker.compose.service=postgres' --format '{{.Names}}' 2>/dev/null || true)"
  if [[ -n "$matches" ]]; then
    [[ "$(printf '%s\n' "$matches" | wc -l | tr -d ' ')" == "1" ]] || { echo "refusing ambiguous $project PostgreSQL selection" >&2; exit 1; }
    postgres_container="$matches"
  elif ! command -v psql >/dev/null 2>&1; then
    echo "psql is required when the $project PostgreSQL container is unavailable" >&2
    exit 1
  fi
}

admin_sql() {
  local sql="$1"
  if [[ -n "$postgres_container" ]]; then
    docker exec "$postgres_container" psql -v ON_ERROR_STOP=1 -U kupilot_dev -d postgres -c "$sql" >/dev/null
  else
    psql "$admin_database_url" -v ON_ERROR_STOP=1 -c "$sql" >/dev/null
  fi
}

database_sql() {
  local sql="$1"
  if [[ -n "$postgres_container" ]]; then
    docker exec "$postgres_container" psql -v ON_ERROR_STOP=1 -U kupilot_dev -d "$temporary_database" -c "$sql" >/dev/null
  else
    psql "$upgrade_database_url" -v ON_ERROR_STOP=1 -c "$sql" >/dev/null
  fi
}

database_scalar() {
  local sql="$1"
  if [[ -n "$postgres_container" ]]; then
    docker exec "$postgres_container" psql -At -v ON_ERROR_STOP=1 -U kupilot_dev -d "$temporary_database" -c "$sql"
  else
    psql "$upgrade_database_url" -At -v ON_ERROR_STOP=1 -c "$sql"
  fi
}

restore_helm() {
  [[ "$helm_changed" == "1" && -n "$original_revision" ]] || return 0
  helm rollback "$release" "$original_revision" --namespace "$namespace" --wait --timeout 5m >/dev/null || true
  helm_changed=0
}

cleanup() {
  local exit_code=$?
  trap - EXIT INT TERM
  restore_helm
  if [[ "$database_created" == "1" ]]; then
    admin_sql "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname='$temporary_database' AND pid<>pg_backend_pid()" || exit_code=1
    admin_sql "DROP DATABASE IF EXISTS $temporary_database" || exit_code=1
  fi
  rm -rf "$temporary_directory"
  exit "$exit_code"
}
trap cleanup EXIT INT TERM

find_postgres
mkdir -p "$n_directory" "$n_plus_one_directory"
for migration in migrations/*.sql; do
  filename="$(basename "$migration")"
  version="${filename%%_*}"
  if (( 10#$version <= 34 )); then
    cp "$migration" "$n_directory/$filename"
    cp "$migration" "$n_plus_one_directory/$filename"
  fi
done
[[ "$(find "$n_directory" -type f -name '*.sql' | wc -l | tr -d ' ')" == "34" ]] || { echo "expected 34 N migrations" >&2; exit 1; }

go build -o "$migrator_binary" ./cmd/migrator
admin_sql "CREATE DATABASE $temporary_database"
database_created=1

echo "UPGRADE-MIGRATION: apply and repeat version N=34"
DATABASE_URL="$upgrade_database_url" MIGRATIONS_DIR="$n_directory" "$migrator_binary" >/dev/null
DATABASE_URL="$upgrade_database_url" MIGRATIONS_DIR="$n_directory" "$migrator_binary" >/dev/null
database_sql "INSERT INTO projects(id,tenant_id,name,slug) VALUES('90000000-0000-0000-0000-000000000001','10000000-0000-0000-0000-000000000001','Upgrade Sentinel','upgrade-sentinel')"
[[ "$(database_scalar 'SELECT max(version) FROM kupilot_schema_migrations')" == "34" ]] || { echo "version N did not converge to 34" >&2; exit 1; }

echo "UPGRADE-MIGRATION: interrupted N+1 rolls back atomically"
printf '%s\n' '-- +goose Up' 'ALTER TABLE projects ADD COLUMN upgrade_interruption_probe text;' 'SELECT 1/0;' '-- +goose Down' 'ALTER TABLE projects DROP COLUMN IF EXISTS upgrade_interruption_probe;' >"$n_plus_one_directory/00035_interrupted_probe.sql"
if DATABASE_URL="$upgrade_database_url" MIGRATIONS_DIR="$n_plus_one_directory" "$migrator_binary" >"$temporary_directory/interrupted.log" 2>&1; then
  echo "intentionally failing migration unexpectedly succeeded" >&2
  exit 1
fi
[[ "$(database_scalar "SELECT count(*) FROM kupilot_schema_migrations WHERE version=35")" == "0" ]] || { echo "failed migration recorded version 35" >&2; exit 1; }
[[ "$(database_scalar "SELECT count(*) FROM information_schema.columns WHERE table_name='projects' AND column_name='upgrade_interruption_probe'")" == "0" ]] || { echo "failed migration left a partial schema mutation" >&2; exit 1; }

rm "$n_plus_one_directory/00035_interrupted_probe.sql"
cp migrations/00035_volume_retention_delete.sql "$n_plus_one_directory/"
if awk '/-- \+goose Up/{up=1;next}/-- \+goose Down/{up=0}up' migrations/00035_volume_retention_delete.sql | grep -Eiq '(DROP[[:space:]]|RENAME[[:space:]]|ALTER[[:space:]]+COLUMN|SET[[:space:]]+NOT[[:space:]]+NULL)'; then
  echo "N+1 migration contains a rollback-incompatible destructive change" >&2
  exit 1
fi

echo "UPGRADE-MIGRATION: concurrent N+1 migrators serialize and preserve data"
set +e
DATABASE_URL="$upgrade_database_url" MIGRATIONS_DIR="$n_plus_one_directory" "$migrator_binary" >"$temporary_directory/migrator-one.log" 2>&1 &
first_pid=$!
DATABASE_URL="$upgrade_database_url" MIGRATIONS_DIR="$n_plus_one_directory" "$migrator_binary" >"$temporary_directory/migrator-two.log" 2>&1 &
second_pid=$!
wait "$first_pid"; first_status=$?
wait "$second_pid"; second_status=$?
set -e
[[ "$first_status" == "0" && "$second_status" == "0" ]] || { echo "concurrent migrators failed: first=$first_status second=$second_status" >&2; exit 1; }
DATABASE_URL="$upgrade_database_url" MIGRATIONS_DIR="$n_plus_one_directory" "$migrator_binary" >/dev/null
[[ "$(database_scalar 'SELECT count(*) FROM kupilot_schema_migrations')" == "35" ]] || { echo "N+1 migration history is incomplete" >&2; exit 1; }
[[ "$(database_scalar "SELECT count(*) FROM projects WHERE slug='upgrade-sentinel'")" == "1" ]] || { echo "N+1 migration lost existing data" >&2; exit 1; }
[[ "$(database_scalar "SELECT count(*) FROM information_schema.columns WHERE table_name='application_volumes' AND column_name IN ('detached_at','deleted_at')")" == "2" ]] || { echo "N+1 schema columns are missing" >&2; exit 1; }
database_sql "SELECT id,name,slug,status,resource_version FROM projects WHERE slug='upgrade-sentinel';"

if [[ "${KUPILOT_UPGRADE_SKIP_HELM:-false}" != "true" ]]; then
  echo "UPGRADE-HELM: repeated upgrade and rollback on $context"
  kubectl --context "$context" get namespace "$namespace" >/dev/null
  original_revision="$(helm status "$release" --namespace "$namespace" -o json | jq -r '.version')"
  original_worker_interval="$(helm get values "$release" --namespace "$namespace" -o json | jq -r '.worker.pollInterval // "1s"')"
  main_schema_before="$(docker exec "$postgres_container" psql -At -U kupilot_dev -d kupilot_dev -c 'SELECT max(version) FROM kupilot_schema_migrations')"
  main_projects_before="$(docker exec "$postgres_container" psql -At -U kupilot_dev -d kupilot_dev -c 'SELECT count(*) FROM projects')"
  helm_changed=1
  helm upgrade --install "$release" deploy/helm/kubepilot --namespace "$namespace" --reuse-values --atomic --timeout 5m --set worker.pollInterval=2s >/dev/null
  helm upgrade --install "$release" deploy/helm/kubepilot --namespace "$namespace" --reuse-values --atomic --timeout 5m --set worker.pollInterval=2s >/dev/null
  helm upgrade --install "$release" deploy/helm/kubepilot --namespace "$namespace" --reuse-values --atomic --timeout 5m --set worker.pollInterval=3s >/dev/null
  for deployment in kupilot-api kupilot-web kupilot-worker kupilot-scheduler kupilot-provisioner kupilot-agent-hub; do
    kubectl --context "$context" -n "$namespace" rollout status "deployment/$deployment" --timeout=120s >/dev/null
  done
  helm rollback "$release" "$original_revision" --namespace "$namespace" --wait --timeout 5m >/dev/null
  helm_changed=0
  restored_worker_interval="$(helm get values "$release" --namespace "$namespace" -o json | jq -r '.worker.pollInterval // "1s"')"
  [[ "$restored_worker_interval" == "$original_worker_interval" ]] || { echo "Helm rollback did not restore worker interval" >&2; exit 1; }
  [[ "$(docker exec "$postgres_container" psql -At -U kupilot_dev -d kupilot_dev -c 'SELECT max(version) FROM kupilot_schema_migrations')" == "$main_schema_before" ]] || { echo "Helm cycle changed the main schema unexpectedly" >&2; exit 1; }
  [[ "$(docker exec "$postgres_container" psql -At -U kupilot_dev -d kupilot_dev -c 'SELECT count(*) FROM projects')" == "$main_projects_before" ]] || { echo "Helm cycle changed main project data" >&2; exit 1; }
  kubectl --context "$context" -n "$namespace" wait --for=condition=Available deployment --all --timeout=120s >/dev/null
  scripts/dev/e2e-kind.sh
fi

echo "KubePilot WP-12 upgrade matrix passed"
