#!/bin/sh
set -eu
role="${1:-}"
version="${2:-}"
case "$role" in server|agent) ;; *) echo "invalid RKE2 role" >&2; exit 64;; esac
case "$version" in v[0-9]*+rke2r[0-9]*) ;; *) echo "invalid RKE2 version" >&2; exit 64;; esac
: "${KUPILOT_RKE2_ARTIFACT_PATH:?missing offline RKE2 artifact path}"
: "${KUPILOT_RKE2_ARTIFACT_SHA256:?missing offline RKE2 artifact checksum}"
actual="$(sha256sum "$KUPILOT_RKE2_ARTIFACT_PATH" | awk '{print $1}')"
[ "$actual" = "$KUPILOT_RKE2_ARTIFACT_SHA256" ] || { echo "RKE2 artifact checksum mismatch" >&2; exit 65; }
root="${KUPILOT_ROOT_DIR:-}"
mkdir -p "$root/usr/local" "$root/etc/rancher/rke2"
tar -xzf "$KUPILOT_RKE2_ARTIFACT_PATH" -C "$root/usr/local"
config="$root/etc/rancher/rke2/config.yaml"
umask 077
if [ "$role" = agent ]; then
  server="${3:-}"
  credential_file="${4:-}"
  [ -n "$server" ] && [ -s "$credential_file" ] || { echo "RKE2 agent join material is unavailable" >&2; exit 66; }
  token="$(cat "$credential_file")"
  printf 'server: https://%s:9345\ntoken: %s\n' "$server" "$token" >"$config.tmp"
  unset token
else
  printf 'write-kubeconfig-mode: "0600"\n' >"$config.tmp"
fi
mv "$config.tmp" "$config"
systemctl_bin="${KUPILOT_SYSTEMCTL_PATH:-systemctl}"
"$systemctl_bin" daemon-reload
"$systemctl_bin" enable --now "rke2-$role.service"
