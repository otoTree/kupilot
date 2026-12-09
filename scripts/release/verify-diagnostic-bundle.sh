#!/usr/bin/env bash
set -euo pipefail

archive="${1:?usage: verify-diagnostic-bundle.sh <diagnostic.tar.gz>}"
[[ -f "$archive" && -s "$archive" ]] || { echo "diagnostic archive is missing or empty" >&2; exit 1; }

temporary="$(mktemp -d)"
trap 'rm -rf "$temporary"' EXIT
while IFS= read -r entry; do
  [[ -n "$entry" && "$entry" != /* && "$entry" != *".."* ]] || {
    echo "unsafe diagnostic archive entry: $entry" >&2
    exit 1
  }
done < <(tar -tzf "$archive")
tar -xzf "$archive" -C "$temporary"

required=(manifest.json healthz.json readyz.json api-v1-version.json version.txt generated-at.txt)
for entry in "${required[@]}"; do
  [[ -f "$temporary/$entry" ]] || { echo "diagnostic archive is missing $entry" >&2; exit 1; }
done
jq -e '.schema_version == 1 and (.entries | type == "array") and (.redaction | type == "string")' "$temporary/manifest.json" >/dev/null
if [[ "$(jq -r '.kubernetes' "$temporary/manifest.json")" == "true" ]]; then
  for entry in kubernetes-version.json kubernetes-deployments.txt kubernetes-pods.txt kubernetes-jobs.txt; do
    [[ -f "$temporary/$entry" ]] || { echo "diagnostic Kubernetes collection is missing $entry" >&2; exit 1; }
  done
fi

while IFS= read -r -d '' entry; do
  [[ "$(wc -c <"$entry" | tr -d ' ')" -le 1048576 ]] || { echo "oversized diagnostic entry: $entry" >&2; exit 1; }
done < <(find "$temporary" -type f -print0)

if rg -n --hidden --pcre2 '(-----BEGIN [A-Z ]*PRIVATE KEY-----|postgres(?:ql)?://[^:/\s]+:(?!\[REDACTED\])[^@/\s]+@|authorization\s*:\s*bearer\s+(?!\[REDACTED\])\S+|"(?:password|passwd|token|secret|client_secret|access_key_secret)"\s*:\s*"(?!\[REDACTED\])[^"\s]+")' "$temporary"; then
  echo "diagnostic archive contains an unredacted credential pattern" >&2
  exit 1
fi

echo "diagnostic bundle verification passed: $archive"
