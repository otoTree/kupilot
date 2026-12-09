#!/usr/bin/env bash
set -euo pipefail
curl --noproxy '*' --fail --silent http://127.0.0.1:18080/healthz >/dev/null
kubectl --context kind-kupilot-dev -n kupilot-system get deployment kupilot-api >/dev/null
echo "kind smoke test passed"
