#!/usr/bin/env bash
set -euo pipefail

export DATABASE_URL="${DATABASE_URL:-postgres://kupilot_dev:kupilot_dev_only@127.0.0.1:15432/kupilot_dev?sslmode=disable}"
export MIGRATIONS_DIR="${MIGRATIONS_DIR:-migrations}"
go run ./cmd/migrator
