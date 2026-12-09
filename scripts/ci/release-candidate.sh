#!/usr/bin/env bash
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$root"
export NO_PROXY="127.0.0.1,localhost,::1"
export no_proxy="$NO_PROXY"

protected_snapshot() {
  local container id health
  {
    while IFS= read -r container; do
      [[ -n "$container" ]] || continue
      id="$(docker inspect --format '{{.Id}}' "$container")"
      health="$(docker inspect --format '{{.State.Status}} {{if .State.Health}}{{.State.Health.Status}}{{else}}no-healthcheck{{end}}' "$container")"
      printf 'container %s %s\n' "${id:0:12}" "$health"
    done < <(docker ps -a --filter 'label=com.docker.compose.project=kinelyx-infra' --format '{{.Names}}' | sort)
    docker network ls --filter 'label=com.docker.compose.project=kinelyx-infra' --format 'network {{.ID}} {{.Name}}' | sort
    docker volume ls --filter 'label=com.docker.compose.project=kinelyx-infra' --format 'volume {{.Name}}' | sort
  }
}

protected_before="$(protected_snapshot)"
verify_protected() {
  local current
  current="$(protected_snapshot)"
  [[ "$current" == "$protected_before" ]] || {
    echo "protected kinelyx-infra assets changed during release-candidate validation" >&2
    diff -u <(printf '%s\n' "$protected_before") <(printf '%s\n' "$current") >&2 || true
    return 1
  }
}
trap verify_protected EXIT INT TERM

[[ "$(printf '%s\n' "$protected_before" | grep -cE '^container [0-9a-f]{12} running healthy$')" == "3" ]] || {
  echo "release-candidate validation requires the three protected containers to remain healthy" >&2
  exit 1
}

make doctor
go test ./...
go vet ./...
go test -tags=integration ./tests/integration/...
pnpm --dir apps/web test -- --run
pnpm --dir apps/web build
pnpm --dir apps/web test:e2e
buf lint
buf generate
helm lint deploy/helm/kubepilot
helm template kupilot-dev deploy/helm/kubepilot --set global.imagePullPolicy=Never >/tmp/kupilot-rc-rendered.yaml
./install.sh --mode kubernetes --dry-run >/dev/null
./install.sh --mode standalone --dry-run >/dev/null
make test-installer
make test-backup-restore
scripts/dev/e2e-kind.sh
kubectl --context kind-kupilot-dev -n kupilot-system wait --for=condition=Available deployment --all --timeout=180s
scripts/dev/e2e-agent-mtls.sh
scripts/dev/e2e-governance-oidc.sh

make test-security
make test-performance
make test-upgrade
make test-faults

diagnostic="dist/release/kupilot-diagnostic.tar.gz"
mkdir -p "$(dirname "$diagnostic")"
go run ./cmd/kubepilotctl diagnose \
  --api http://127.0.0.1:18080 \
  --kube-context kind-kupilot-dev \
  --namespace kupilot-system \
  --output "$diagnostic"
scripts/release/verify-diagnostic-bundle.sh "$diagnostic"

if [[ "${KUPILOT_RC_REUSE_DEV_IMAGES:-false}" == "true" ]]; then
  KUPILOT_REUSE_DEV_IMAGES=true make release-artifacts
else
  KUPILOT_RELEASE_PLATFORM=linux/amd64 KUPILOT_REQUIRE_REBUILT=true KUPILOT_PULL_MISSING_IMAGES=true make release-artifacts
fi
verify_protected
echo "KubePilot release-candidate automated gate passed"
