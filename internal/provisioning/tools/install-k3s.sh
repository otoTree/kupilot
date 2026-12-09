#!/bin/sh
set -eu
role="${1:-}"
version="${2:-}"
case "$role" in server|agent) ;; *) echo "invalid k3s role" >&2; exit 64;; esac
case "$version" in v[0-9]*+k3s[0-9]*) ;; *) echo "invalid k3s version" >&2; exit 64;; esac
: "${KUPILOT_K3S_ARTIFACT_PATH:?missing offline k3s artifact path}"
: "${KUPILOT_K3S_ARTIFACT_SHA256:?missing offline k3s artifact checksum}"
actual="$(sha256sum "$KUPILOT_K3S_ARTIFACT_PATH" | awk '{print $1}')"
[ "$actual" = "$KUPILOT_K3S_ARTIFACT_SHA256" ] || { echo "k3s artifact checksum mismatch" >&2; exit 65; }
root="${KUPILOT_ROOT_DIR:-}"
install -d -m 0755 "$root/usr/local/bin" "$root/etc/systemd/system" "$root/etc/rancher/k3s"
install -m 0755 "$KUPILOT_K3S_ARTIFACT_PATH" "$root/usr/local/bin/k3s"
service="k3s"
arguments="server"
if [ "$role" = agent ]; then
  service="k3s-agent"
  server="${3:-}"
  credential_file="${4:-}"
  [ -n "$server" ] && [ -s "$credential_file" ] || { echo "k3s agent join material is unavailable" >&2; exit 66; }
  token="$(cat "$credential_file")"
  umask 077
  printf 'server: https://%s:6443\ntoken: %s\n' "$server" "$token" >"$root/etc/rancher/k3s/config.yaml.tmp"
  mv "$root/etc/rancher/k3s/config.yaml.tmp" "$root/etc/rancher/k3s/config.yaml"
  unset token
  arguments="agent"
fi
cat >"$root/etc/systemd/system/$service.service.tmp" <<EOF
[Unit]
Description=KubePilot managed k3s $role
After=network-online.target
[Service]
Type=notify
ExecStart=$root/usr/local/bin/k3s $arguments
Restart=always
[Install]
WantedBy=multi-user.target
EOF
mv "$root/etc/systemd/system/$service.service.tmp" "$root/etc/systemd/system/$service.service"
systemctl_bin="${KUPILOT_SYSTEMCTL_PATH:-systemctl}"
"$systemctl_bin" daemon-reload
"$systemctl_bin" enable --now "$service.service"
