#!/usr/bin/env bash
set -euo pipefail

cluster="${KIND_CLUSTER:-kupilot-dev}"
if [[ "$cluster" != "kupilot-dev" ]]; then
  echo "refusing unexpected kind cluster name: $cluster" >&2
  exit 1
fi
if kind get clusters 2>/dev/null | grep -qx "$cluster"; then
  echo "kind cluster $cluster already exists"
  exit 0
fi
image="${KIND_NODE_IMAGE:-kindest/node:v1.36.1@sha256:3489c7674813ba5d8b1a9977baea8a6e553784dab7b84759d1014dbd78f7ebd5}"
kind create cluster --name "$cluster" --config deploy/kind/kind.yml --image "$image"
