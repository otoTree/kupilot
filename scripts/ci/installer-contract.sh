#!/usr/bin/env bash
set -euo pipefail

root="$(cd "$(dirname "$0")/../.." && pwd)"
temporary="$(mktemp -d)"
trap 'rm -rf "$temporary"' EXIT
bundle="$temporary/kubepilot bundle"
fake_bin="$temporary/bin"
mkdir -p "$bundle/chart" "$fake_bin"
cp "$root/install.sh" "$bundle/install.sh"
cp "$root/tests/fixtures/fake-helm.sh" "$fake_bin/helm"
chmod 0755 "$bundle/install.sh" "$fake_bin/helm"
touch "$bundle/chart/kubepilot-0.1.0.tgz"
printf 'global: {imagePullPolicy: IfNotPresent}\n' >"$bundle/offline-values.yaml"
printf 'api: {oidcClientID: contract-test}\n' >"$temporary/validation.yaml"

capture="$temporary/arguments.txt"
PATH="$fake_bin:$PATH" INSTALLER_CAPTURE="$capture" "$bundle/install.sh" \
  --mode kubernetes --config "$temporary/validation.yaml" --dry-run >/dev/null

rg -Fxq "$bundle/chart/kubepilot-0.1.0.tgz" "$capture"
rg -Fxq "$bundle/offline-values.yaml" "$capture"
rg -Fxq "$temporary/validation.yaml" "$capture"
rg -Fxq 'deploymentMode=kubernetes' "$capture"

if PATH="$fake_bin:$PATH" INSTALLER_CAPTURE="$capture" "$bundle/install.sh" \
  --mode kubernetes --config "$temporary/missing.yaml" --dry-run >/dev/null 2>&1; then
  echo "installer accepted a missing config file" >&2
  exit 1
fi

rendered="$temporary/external-validation.yaml"
certificate="$temporary/hub.crt"
helm template kupilot "$root/deploy/helm/kubepilot" \
  -f "$root/deploy/examples/external-validation-values.yaml" >"$rendered"
rg -Fq 'nodePort: 30443' "$rendered"
rg -Fq 'name: KUPILOT_CORS_ALLOWED_ORIGIN' "$rendered"
rg -Fq 'name: KUPILOT_BOOTSTRAP_ADMIN_SUBJECT' "$rendered"
awk '/tls.crt:/{print $2}' "$rendered" | base64 --decode >"$certificate"
openssl x509 -in "$certificate" -noout -text | rg -Fq 'DNS:hub.example.com'

echo "installer source and packaged Chart contract passed"
