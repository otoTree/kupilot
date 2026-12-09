#!/usr/bin/env bash
set -euo pipefail

bundle="$(cd "$(dirname "$0")" && pwd)"
runtime="auto"
kind_cluster="kupilot-dev"
while [[ $# -gt 0 ]]; do
  case "$1" in
    --runtime) runtime="$2"; shift 2 ;;
    --kind-cluster) kind_cluster="$2"; shift 2 ;;
    *) echo "unknown argument: $1" >&2; exit 2 ;;
  esac
done
if command -v sha256sum >/dev/null 2>&1; then
  (cd "$bundle" && sha256sum -c SHA256SUMS >/dev/null)
elif command -v shasum >/dev/null 2>&1; then
  (cd "$bundle" && shasum -a 256 -c SHA256SUMS >/dev/null)
else
  echo "sha256sum or shasum is required to verify the release bundle" >&2
  exit 1
fi
archive="$bundle/images/images.tar"
if [[ "$runtime" == "auto" ]]; then
  if command -v k3s >/dev/null 2>&1; then runtime="k3s"
  elif command -v kind >/dev/null 2>&1 && kind get clusters 2>/dev/null | grep -Fxq "$kind_cluster"; then runtime="kind"
  elif command -v docker >/dev/null 2>&1; then runtime="docker"
  elif command -v ctr >/dev/null 2>&1; then runtime="containerd"
  else echo "no supported image runtime was found" >&2; exit 1
  fi
fi
case "$runtime" in
  k3s) k3s ctr images import "$archive" ;;
  kind) kind load image-archive --name "$kind_cluster" "$archive" ;;
  docker) docker load --input "$archive" ;;
  containerd) ctr --namespace k8s.io images import "$archive" ;;
  *) echo "runtime must be auto, k3s, kind, docker or containerd" >&2; exit 2 ;;
esac
echo "offline images loaded with runtime=$runtime"
