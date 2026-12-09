#!/bin/sh
set -eu
: "${KUPILOT_CLUSTER_NAME:?missing cluster name}"
verifier="${KUPILOT_RKE2_VERIFY_PATH:-/opt/kupilot/bin/verify-rke2}"
if [ ! -x "$verifier" ]; then echo "RKE2 verifier is unavailable" >&2; exit 44; fi
"$verifier" "$KUPILOT_CLUSTER_NAME"
