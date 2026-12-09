SHELL := /bin/bash
.DEFAULT_GOAL := help

COMPOSE_PROJECT := kupilot-dev
COMPOSE_FILE := deploy/dev/compose.yml
ENV_FILE := $(if $(wildcard .env.local),.env.local,.env.example)
COMPOSE := docker compose -p $(COMPOSE_PROJECT) --env-file $(ENV_FILE) -f $(COMPOSE_FILE)
KIND_CLUSTER := kupilot-dev

.PHONY: help doctor generate fmt lint dev-up dev-down dev-run dev-stop dev-status dev-reset db-migrate certs kind-up kind-down dev-deploy test-unit test-integration test-installer test-security test-faults test-performance test-upgrade test-e2e-local test-e2e-agent-registration test-e2e-agent-mtls test-e2e-agent-resources test-backup-restore test-release-candidate fault-status release-artifacts web-install web-dev

help:
	@awk 'BEGIN {FS = ":.*##"; printf "KubePilot development commands:\n"} /^[a-zA-Z0-9_-]+:.*##/ {printf "  %-22s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

doctor: ## Check local tools, Docker isolation and ports
	@ENV_FILE=$(ENV_FILE) COMPOSE_PROJECT=$(COMPOSE_PROJECT) scripts/dev/doctor.sh

generate: ## Generate protobuf sources
	buf generate

fmt: ## Format Go and frontend sources
	gofmt -w $$(find cmd agent internal -name '*.go' -type f)
	pnpm --dir apps/web format

lint: ## Run static checks without rewriting
	go vet ./...
	buf lint
	pnpm --dir apps/web lint

dev-up: doctor ## Start isolated development dependencies
	$(COMPOSE) up -d postgres redis nats minio minio-init dex
	@scripts/dev/wait-services.sh
	@scripts/dev/migrate.sh

dev-down: ## Stop KubePilot dependencies and retain data
	@scripts/dev/processes.sh stop
	$(COMPOSE) down

dev-run: ## Start API and Web with project PID ownership
	@scripts/dev/processes.sh start

dev-stop: ## Stop only PID-owned API and Web processes
	@scripts/dev/processes.sh stop

dev-status: ## Show PID-owned API and Web status
	@scripts/dev/processes.sh status

dev-reset: ## Delete only kupilot-dev data after explicit confirmation
	@COMPOSE_FILE=$(COMPOSE_FILE) ENV_FILE=$(ENV_FILE) COMPOSE_PROJECT=$(COMPOSE_PROJECT) scripts/dev/reset.sh

db-migrate: ## Apply development SQL migrations
	@scripts/dev/migrate.sh

certs: ## Generate local mTLS certificates under .dev/certs
	@scripts/dev/certs.sh

kind-up: dev-stop doctor ## Create the named Docker Desktop kind cluster
	@KIND_CLUSTER=$(KIND_CLUSTER) scripts/dev/kind-up.sh

kind-down: ## Delete only the named KubePilot kind cluster
	@KIND_CLUSTER=$(KIND_CLUSTER) scripts/dev/kind-down.sh

dev-deploy: certs kind-up ## Build, load and deploy API/Agent to kind
	@scripts/dev/deploy-kind.sh

test-unit: ## Run Go and frontend unit tests
	go test ./...
	pnpm --dir apps/web test -- --run

test-integration: dev-up ## Run dependency integration checks
	go test -tags=integration ./tests/integration/...

test-installer: ## Verify source and release-bundle installer discovery
	@scripts/ci/installer-contract.sh

test-security: ## Run the WP-12 blocking security matrix
	@scripts/ci/security-matrix.sh

test-faults: doctor ## Run scoped dependency and kind Pod recovery faults
	@scripts/ci/fault-matrix.sh

test-performance: doctor ## Run the WP-12 local performance and capacity matrix
	@scripts/ci/performance-matrix.sh

test-upgrade: doctor ## Run migration interruption and Helm upgrade/rollback gates
	@scripts/ci/upgrade-matrix.sh

test-e2e-local: dev-deploy ## Run local kind smoke tests
	@scripts/dev/e2e-kind.sh

test-e2e-agent-registration: ## Verify one-time Agent registration against the running kind API
	@scripts/dev/e2e-agent-registration.sh

test-e2e-agent-mtls: ## Verify Agent mTLS, resource sync, command recovery and revocation in kind
	@scripts/dev/e2e-agent-mtls.sh

test-e2e-agent-resources: test-e2e-agent-mtls ## Verify Secret-safe Agent resource synchronization in kind

test-backup-restore: ## Restore a dump into an isolated temporary PostgreSQL database
	@scripts/ci/backup-restore.sh

test-release-candidate: ## Run every automated release-candidate gate
	@scripts/ci/release-candidate.sh

fault-status: ## Show only KubePilot fault-injection targets
	@scripts/dev/fault-inject.sh status

release-artifacts: ## Generate lock, checksum, SBOM and validation bundle
	@scripts/release/build-artifacts.sh

web-install: ## Install frontend dependencies
	pnpm --dir apps/web install

web-dev: ## Run Vite on the isolated host port
	pnpm --dir apps/web dev
