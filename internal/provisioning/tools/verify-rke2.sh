#!/bin/sh
set -eu
root="${KUPILOT_ROOT_DIR:-}"
kubectl="$root/var/lib/rancher/rke2/bin/kubectl"
kubeconfig="$root/etc/rancher/rke2/rke2.yaml"
[ -x "$kubectl" ] && [ -s "$kubeconfig" ] || { echo "RKE2 verification assets unavailable" >&2; exit 67; }
result="$($kubectl --kubeconfig "$kubeconfig" get --raw=/readyz)"
[ "$result" = ok ] || { echo "RKE2 API is not ready" >&2; exit 68; }
