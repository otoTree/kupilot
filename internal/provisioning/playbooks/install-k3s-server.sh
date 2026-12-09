#!/bin/sh
set -eu
: "${KUPILOT_KUBERNETES_VERSION:?missing Kubernetes version}"
: "${KUPILOT_PLAYBOOK_VERSION:?missing playbook version}"
root="${KUPILOT_ROOT_DIR:-}"
state_dir="$root/var/lib/kupilot"
marker="$state_dir/k3s-server.version"
desired="$KUPILOT_PLAYBOOK_VERSION:$KUPILOT_KUBERNETES_VERSION"
if [ -f "$marker" ] && [ "$(cat "$marker")" = "$desired" ]; then exit 0; fi
installer="${KUPILOT_K3S_INSTALLER_PATH:-/opt/kupilot/bin/install-k3s}"
if [ ! -x "$installer" ]; then echo "k3s installer is unavailable" >&2; exit 42; fi
"$installer" server "$KUPILOT_KUBERNETES_VERSION"
mkdir -p "$state_dir"
umask 077
tmp="$marker.tmp.$$"
printf '%s\n' "$desired" >"$tmp"
mv "$tmp" "$marker"
