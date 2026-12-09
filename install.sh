#!/usr/bin/env bash
set -euo pipefail

mode="standalone"
config=""
chart="${KUPILOT_CHART:-}"
dry_run=0
namespace="kupilot-system"
k3s_version="${KUPILOT_K3S_VERSION:-v1.32.7+k3s1}"
script_dir="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"

while [[ $# -gt 0 ]]; do
  case "$1" in
    --mode) mode="$2"; shift 2 ;;
    --config) config="$2"; shift 2 ;;
    --chart) chart="$2"; shift 2 ;;
    --namespace) namespace="$2"; shift 2 ;;
    --dry-run) dry_run=1; shift ;;
    *) echo "unknown argument: $1" >&2; exit 2 ;;
  esac
done

[[ "$mode" == "standalone" || "$mode" == "kubernetes" ]] || { echo "mode must be standalone or kubernetes" >&2; exit 2; }
command -v helm >/dev/null || { echo "helm is required" >&2; exit 1; }
[[ -z "$config" || -f "$config" ]] || { echo "config file does not exist: $config" >&2; exit 1; }

if [[ -z "$chart" ]]; then
  if [[ -d "$script_dir/deploy/helm/kubepilot" ]]; then
    chart="$script_dir/deploy/helm/kubepilot"
  else
    shopt -s nullglob
    packaged_charts=("$script_dir"/chart/kubepilot-*.tgz)
    shopt -u nullglob
    [[ "${#packaged_charts[@]}" == "1" ]] || { echo "unable to locate exactly one packaged KubePilot Chart beside install.sh; pass --chart" >&2; exit 1; }
    chart="${packaged_charts[0]}"
  fi
fi
[[ -e "$chart" ]] || { echo "Chart does not exist: $chart" >&2; exit 1; }

values=()
[[ -f "$script_dir/offline-values.yaml" ]] && values+=(-f "$script_dir/offline-values.yaml")
[[ -n "$config" ]] && values+=(-f "$config")
values+=(--set "deploymentMode=$mode")

if [[ "$dry_run" == "1" ]]; then
  helm template kupilot "$chart" --namespace "$namespace" "${values[@]}" >/dev/null
  echo "preflight passed: mode=$mode namespace=$namespace chart=$chart"
  exit 0
fi

if [[ "$mode" == "standalone" ]]; then
  [[ "$(uname -s)" == "Linux" && "$(uname -m)" == "x86_64" ]] || { echo "standalone installation is supported only on Ubuntu 24.04 amd64; macOS may use --dry-run or kind" >&2; exit 1; }
  if [[ -r /etc/os-release ]]; then
    . /etc/os-release
    [[ "${ID:-}" == "ubuntu" && "${VERSION_ID:-}" == "24.04" ]] || { echo "standalone installation requires Ubuntu 24.04" >&2; exit 1; }
  fi
  if ! command -v k3s >/dev/null; then
    command -v curl >/dev/null || { echo "curl is required to install pinned k3s" >&2; exit 1; }
    installer="$(mktemp)"
    trap 'rm -f "$installer"' EXIT
    curl --fail --silent --show-error --location https://get.k3s.io -o "$installer"
    chmod 0700 "$installer"
    INSTALL_K3S_VERSION="$k3s_version" sh "$installer" --disable traefik --write-kubeconfig-mode 0600
  fi
  k3s --version | grep -Fq "${k3s_version#v}" || { echo "installed k3s does not match pinned version $k3s_version" >&2; exit 1; }
  export KUBECONFIG="${KUBECONFIG:-/etc/rancher/k3s/k3s.yaml}"
  kubectl wait --for=condition=Ready node --all --timeout=5m
  if [[ -f "$script_dir/images/images.tar" && -x "$script_dir/load-offline-images.sh" ]]; then
    "$script_dir/load-offline-images.sh" --runtime k3s
  fi
fi

command -v kubectl >/dev/null || { echo "kubectl is required" >&2; exit 1; }
helm upgrade --install kupilot "$chart" --namespace "$namespace" --create-namespace --atomic --timeout 10m "${values[@]}"
kubectl -n "$namespace" rollout status deployment --all --timeout=5m
echo "KubePilot installed"
