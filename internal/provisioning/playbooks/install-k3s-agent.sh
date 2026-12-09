#!/bin/sh
set -eu
: "${KUPILOT_KUBERNETES_VERSION:?missing Kubernetes version}"
: "${KUPILOT_PLAYBOOK_VERSION:?missing playbook version}"
: "${KUPILOT_SERVER_ADDRESS:?missing server address}"
root="${KUPILOT_ROOT_DIR:-}"
state_dir="$root/var/lib/kupilot"
marker="$state_dir/k3s-agent.version"
desired="$KUPILOT_PLAYBOOK_VERSION:$KUPILOT_KUBERNETES_VERSION:$KUPILOT_SERVER_ADDRESS"
if [ -f "$marker" ] && [ "$(cat "$marker")" = "$desired" ]; then exit 0; fi
credential_file="${KUPILOT_JOIN_CREDENTIAL_FILE:-$root/var/lib/kupilot/join-credential}"
if [ ! -f "$credential_file" ]; then echo "k3s join credential file is unavailable" >&2; exit 43; fi
installer="${KUPILOT_K3S_INSTALLER_PATH:-/opt/kupilot/bin/install-k3s}"
if [ ! -x "$installer" ]; then echo "k3s installer is unavailable" >&2; exit 42; fi
"$installer" agent "$KUPILOT_KUBERNETES_VERSION" "$KUPILOT_SERVER_ADDRESS" "$credential_file"
mkdir -p "$state_dir"
umask 077
tmp="$marker.tmp.$$"
printf '%s\n' "$desired" >"$tmp"
mv "$tmp" "$marker"
