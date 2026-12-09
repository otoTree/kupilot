#!/bin/sh
set -eu
: "${KUPILOT_CLUSTER_NAME:?missing cluster name}"
verifier="${KUPILOT_K3S_VERIFY_PATH:-/opt/kupilot/bin/verify-k3s}"
if [ ! -x "$verifier" ]; then echo "k3s verifier is unavailable" >&2; exit 44; fi
"$verifier" "$KUPILOT_CLUSTER_NAME"
