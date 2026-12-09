#!/usr/bin/env bash
set -euo pipefail

bundle="${1:?usage: verify-offline-bundle.sh <bundle-directory>}"
[[ -d "$bundle" && -f "$bundle/manifest.json" && -f "$bundle/images/images.tar" ]] || { echo "invalid offline bundle directory" >&2; exit 1; }
(cd "$bundle" && shasum -a 256 -c SHA256SUMS >/dev/null)
expected_count="$(jq -r '.image_count' "$bundle/manifest.json")"
build_mode="$(jq -r '.build_mode' "$bundle/manifest.json")"
lock_count="$(( $(wc -l <"$bundle/images/images.lock.tsv") - 1 ))"
sbom_count="$(find "$bundle/images/sbom" -type f -name '*.spdx.json' | wc -l | tr -d ' ')"
archive_tags="$(tar -xOf "$bundle/images/images.tar" manifest.json | jq -r '.[].RepoTags[]' | sort -u)"
[[ "$expected_count" -gt 0 && "$lock_count" == "$expected_count" && "$sbom_count" == "$expected_count" ]] || {
  echo "offline bundle count mismatch: manifest=$expected_count lock=$lock_count sbom=$sbom_count" >&2
  exit 1
}
if [[ "${KUPILOT_REQUIRE_REBUILT:-false}" == "true" && "$build_mode" != "rebuilt" ]]; then
  echo "release-candidate verification rejects build_mode=$build_mode" >&2
  exit 1
fi
while IFS=$'\t' read -r image _ _; do
  [[ "$image" == "image" ]] && continue
  grep -Fxq "$image" <<<"$archive_tags" || { echo "image archive is missing $image" >&2; exit 1; }
done <"$bundle/images/images.lock.tsv"
for sbom in "$bundle"/images/sbom/*.spdx.json; do
  jq -e '.spdxVersion == "SPDX-2.3" and (.packages | type == "array") and (.packages | length > 0)' "$sbom" >/dev/null
done
[[ -s "$bundle/chart/kubepilot-0.1.0.tgz" && -s "$bundle/offline-values.yaml" && -s "$bundle/release-candidate-evidence.md" && -s "$bundle/DEPLOYMENT_AND_VALIDATION.md" && -s "$bundle/examples/external-validation-values.yaml" && -s "$bundle/examples/external-validation-report.md" && -x "$bundle/load-offline-images.sh" && -x "$bundle/bin/kubepilotctl" ]] || {
  echo "offline installer material is incomplete" >&2
  exit 1
}
echo "offline bundle verification passed: images=$expected_count build_mode=$build_mode"
