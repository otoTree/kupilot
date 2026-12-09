#!/bin/sh
set -eu
root="${KUPILOT_ROOT_DIR:-}"
k3s="$root/usr/local/bin/k3s"
[ -x "$k3s" ] || { echo "k3s verification binary unavailable" >&2; exit 67; }
result="$($k3s kubectl get --raw=/readyz)"
[ "$result" = ok ] || { echo "k3s API is not ready" >&2; exit 68; }
