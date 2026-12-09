#!/usr/bin/env bash
set -euo pipefail

version="${KUPILOT_VERSION:-0.1.0-rc.1}"
output="${KUPILOT_RELEASE_DIR:-dist/release/$version}"
platform="${KUPILOT_RELEASE_PLATFORM:-linux/$(docker info --format '{{.Architecture}}')}"
pull_missing="${KUPILOT_PULL_MISSING_IMAGES:-false}"
reuse_dev_images="${KUPILOT_REUSE_DEV_IMAGES:-false}"
anonymous_pull="${KUPILOT_ANONYMOUS_PULL:-false}"
anonymous_config=""
build_mode="rebuilt"
[[ "$reuse_dev_images" == "true" ]] && build_mode="local_dev_reuse"
case "$platform" in
  linux/aarch64) platform="linux/arm64" ;;
  linux/x86_64) platform="linux/amd64" ;;
esac
architecture="${platform##*/}"
[[ "$version" =~ ^[0-9A-Za-z._-]+$ ]] || { echo "unsafe release version" >&2; exit 1; }
[[ "$output" == dist/release/* || -n "${KUPILOT_RELEASE_DIR:-}" ]] || { echo "unsafe release output" >&2; exit 1; }
[[ "$platform" == "linux/amd64" || "$platform" == "linux/arm64" ]] || { echo "unsupported release platform: $platform" >&2; exit 1; }

if [[ -z "${CI:-}" ]]; then
  export https_proxy="${https_proxy:-http://127.0.0.1:7897}"
  export http_proxy="${http_proxy:-http://127.0.0.1:7897}"
  export all_proxy="${all_proxy:-socks5://127.0.0.1:7897}"
fi

if rg -n '(^|[[:space:]])image:[[:space:]]+[^[:space:]]+:latest([[:space:]]|$)' deploy; then
  echo "floating latest image is forbidden" >&2
  exit 1
fi

rm -rf "$output" "$output.tar.gz" "$output.tar.gz.sha256"
mkdir -p "$output/images/sbom" "$output/chart" "$output/contracts" "$output/bin" "$output/examples"

cleanup() {
  [[ -z "$anonymous_config" ]] || rm -rf "$anonymous_config"
}
trap cleanup EXIT

pull_image() {
  local image="$1"
  if [[ "$anonymous_pull" == "true" ]]; then
    if [[ -z "$anonymous_config" ]]; then
      anonymous_config="$(mktemp -d)"
      printf '%s\n' '{}' >"$anonymous_config/config.json"
    fi
    DOCKER_CONFIG="$anonymous_config" DOCKER_HOST="$(docker context inspect desktop-linux --format '{{.Endpoints.docker.Host}}' 2>/dev/null || true)" docker pull --platform "$platform" "$image" >/dev/null
  else
    docker pull --platform "$platform" "$image" >/dev/null
  fi
}

build_component() {
  local component="$1" target="$2"
  if [[ "$reuse_dev_images" == "true" ]]; then
    [[ "$(docker image inspect "kupilot/$component:dev" --format '{{.Architecture}}' 2>/dev/null || true)" == "$architecture" ]] || { echo "matching dev image is unavailable for $component" >&2; return 1; }
    docker tag "kupilot/$component:dev" "kupilot/$component:$version"
  else
    docker build --platform "$platform" --build-arg "TARGET=$target" -f build/package/Dockerfile -t "kupilot/$component:$version" . >/dev/null
  fi
}

echo "building KubePilot release images for $platform"
build_component api-server cmd/api-server
build_component worker cmd/worker
build_component scheduler cmd/scheduler
build_component provisioner cmd/provisioner
build_component agent-hub cmd/agent-hub
build_component cluster-agent agent/cluster-agent
if [[ "$reuse_dev_images" == "true" ]]; then
  docker tag kupilot/migrator:dev "kupilot/migrator:$version"
  docker tag kupilot/web:dev "kupilot/web:$version"
else
  docker build --platform "$platform" -f build/package/migrator.Dockerfile -t "kupilot/migrator:$version" . >/dev/null
  docker build --platform "$platform" -f build/package/web.Dockerfile -t "kupilot/web:$version" . >/dev/null
fi

images=(
  "kupilot/api-server:$version"
  "kupilot/web:$version"
  "kupilot/worker:$version"
  "kupilot/scheduler:$version"
  "kupilot/provisioner:$version"
  "kupilot/agent-hub:$version"
  "kupilot/cluster-agent:$version"
  "kupilot/migrator:$version"
  "postgres:16.10-alpine"
  "redis:7.4.5-alpine"
  "nats:2.11.8-alpine"
  "minio/minio:RELEASE.2025-07-23T15-54-02Z"
  "ghcr.io/dexidp/dex:v2.41.1"
)

platform_available() {
  local image="$1" container
  container="$(docker create --pull=never --platform "$platform" "$image" 2>/dev/null)" || return 1
  docker rm "$container" >/dev/null
}

for image in "${images[@]}"; do
  if ! platform_available "$image"; then
    if [[ "$pull_missing" != "true" || "$image" == kupilot/* ]]; then
      echo "required $platform image is missing: $image" >&2
      echo "set KUPILOT_PULL_MISSING_IMAGES=true to pull pinned third-party images" >&2
      exit 1
    fi
    pull_image "$image"
    platform_available "$image" || { echo "image platform mismatch: $image expected=$platform" >&2; exit 1; }
  fi
done

docker save --platform "$platform" --output "$output/images/images.tar" "${images[@]}"
archive_manifest="$(tar -xOf "$output/images/images.tar" manifest.json)"
printf 'image\tconfig_digest\tarchitecture\n' >"$output/images/images.lock.tsv"
for image in "${images[@]}"; do
  config="$(jq -r --arg image "$image" '.[] | select(any(.RepoTags[]?; . == $image)) | .Config' <<<"$archive_manifest")"
  [[ "$config" =~ ^blobs/sha256/[0-9a-f]{64}$ ]] || { echo "archive config digest is missing for $image" >&2; exit 1; }
  printf '%s\tsha256:%s\t%s\n' "$image" "${config##*/}" "$architecture" >>"$output/images/images.lock.tsv"
done

sbom_image() {
  local image="$1" destination="$2" image_archive=""
  if command -v syft >/dev/null 2>&1; then
    syft --platform "$platform" "$image" -o "spdx-json=$destination" >/dev/null
  elif docker scout sbom --help >/dev/null 2>&1; then
    image_archive="$(mktemp)"
    docker save --platform "$platform" --output "$image_archive" "$image"
    if ! docker scout sbom --platform "$platform" --ref "$image" "archive://$image_archive" --format spdx --output "$destination" >/dev/null; then
      rm -f "$image_archive"
      return 1
    fi
    rm -f "$image_archive"
  else
    echo "syft or docker scout sbom is required for image-level SBOM generation" >&2
    return 1
  fi
  jq -e '.spdxVersion == "SPDX-2.3" and (.packages | type == "array") and (.packages | length > 0)' "$destination" >/dev/null
}

for image in "${images[@]}"; do
  safe_name="$(printf '%s' "$image" | tr '/:@' '----')"
  echo "generating image SBOM: $image"
  sbom_image "$image" "$output/images/sbom/$safe_name.spdx.json"
done

cat >"$output/offline-values.yaml" <<YAML
global:
  imagePullPolicy: IfNotPresent
api: {image: "kupilot/api-server:$version"}
web: {image: "kupilot/web:$version"}
worker: {image: "kupilot/worker:$version"}
scheduler: {image: "kupilot/scheduler:$version"}
provisioner: {image: "kupilot/provisioner:$version"}
agentHub: {image: "kupilot/agent-hub:$version"}
clusterAgent: {image: "kupilot/cluster-agent:$version"}
migrator: {image: "kupilot/migrator:$version"}
standalone:
  postgres: {image: "postgres:16.10-alpine"}
  redis: {image: "redis:7.4.5-alpine"}
  nats: {image: "nats:2.11.8-alpine"}
  minio: {image: "minio/minio:RELEASE.2025-07-23T15-54-02Z"}
  dex: {image: "ghcr.io/dexidp/dex:v2.41.1"}
YAML

helm package deploy/helm/kubepilot --destination "$output/chart" --app-version "$version" >/dev/null
commit="$(git rev-parse --short HEAD 2>/dev/null || printf unknown)"
CGO_ENABLED=0 GOOS=linux GOARCH="$architecture" go build -trimpath \
  -ldflags "-s -w -X github.com/kubepilot/kubepilot/internal/buildinfo.Version=$version -X github.com/kubepilot/kubepilot/internal/buildinfo.Commit=$commit" \
  -o "$output/bin/kubepilotctl" ./cmd/kubepilotctl
cp deploy/images.lock "$output/source-images.lock"
cp compatibility-matrix.md "$output/compatibility-matrix.md"
cp docs/mvp/12-开发进度与验证状态.md "$output/validation-status.md"
cp docs/mvp/13-外部验证与未闭环清单.md "$output/external-validation.md"
cp docs/mvp/14-Release-Notes-0.1.0-rc.1.md "$output/RELEASE_NOTES.md"
cp docs/mvp/20-WP12发布候选总门.md "$output/release-candidate-evidence.md"
cp docs/mvp/21-发布候选部署与人工验证总控手册.md "$output/DEPLOYMENT_AND_VALIDATION.md"
cp deploy/examples/external-validation-values.yaml deploy/examples/external-validation-report.md "$output/examples/"
cp api/openapi/kubepilot.yaml "$output/contracts/openapi.yaml"
cp api/proto/kupilot/agent/v1/agent.proto "$output/contracts/agent.proto"
cp install.sh scripts/release/load-offline-images.sh "$output/"
chmod 0755 "$output/install.sh" "$output/load-offline-images.sh" "$output/bin/kubepilotctl"

jq -n --arg version "$version" --arg platform "$platform" --arg build_mode "$build_mode" --arg created_at "$(date -u +%Y-%m-%dT%H:%M:%SZ)" --argjson image_count "${#images[@]}" \
  '{schema_version:1,product:"KubePilot",version:$version,platform:$platform,build_mode:$build_mode,created_at:$created_at,image_count:$image_count}' >"$output/manifest.json"

(cd "$output" && find . -type f ! -name SHA256SUMS -print0 | sort -z | xargs -0 shasum -a 256 >SHA256SUMS)
scripts/release/verify-offline-bundle.sh "$output"
tar -C "$(dirname "$output")" -czf "$output.tar.gz" "$(basename "$output")"
(cd "$(dirname "$output.tar.gz")" && shasum -a 256 "$(basename "$output.tar.gz")") >"$output.tar.gz.sha256"
echo "$output.tar.gz"
