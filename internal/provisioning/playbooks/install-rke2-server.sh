#!/bin/sh
set -eu
: "${KUPILOT_KUBERNETES_VERSION:?missing Kubernetes version}"
: "${KUPILOT_PLAYBOOK_VERSION:?missing playbook version}"
root="${KUPILOT_ROOT_DIR:-}"
state_dir="$root/var/lib/kupilot"
marker="$state_dir/rke2-server.version"
desired="$KUPILOT_PLAYBOOK_VERSION:$KUPILOT_KUBERNETES_VERSION"
if [ -f "$marker" ] && [ "$(cat "$marker")" = "$desired" ]; then exit 0; fi
installer="${KUPILOT_RKE2_INSTALLER_PATH:-/opt/kupilot/bin/install-rke2}"
if [ ! -x "$installer" ]; then echo "RKE2 installer is unavailable" >&2; exit 42; fi
"$installer" server "$KUPILOT_KUBERNETES_VERSION"
mkdir -p "$state_dir"
umask 077
tmp="$marker.tmp.$$"
printf '%s\n' "$desired" >"$tmp"
mv "$tmp" "$marker"
