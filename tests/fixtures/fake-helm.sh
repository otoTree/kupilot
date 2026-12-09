#!/usr/bin/env bash
set -euo pipefail
: "${INSTALLER_CAPTURE:?INSTALLER_CAPTURE is required}"
printf '%s\n' "$@" >"$INSTALLER_CAPTURE"
