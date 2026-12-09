#!/usr/bin/env bash
set -euo pipefail

cluster="${KIND_CLUSTER:-kupilot-dev}"
if [[ "$cluster" != "kupilot-dev" ]]; then
  echo "refusing unexpected kind cluster name: $cluster" >&2
  exit 1
fi
kind delete cluster --name "$cluster"

