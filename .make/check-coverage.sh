#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
MIN_COVERAGE="80.0"

TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT

export XDG_CONFIG_HOME="$TMP_DIR/config"
export XDG_DATA_HOME="$TMP_DIR/data"
export ZARAH_NO_SSH_CONFIG=1
unset ZARAH_CONFIG ZARAH_DATA_DIR ZARAH_MACHINE_ID ZARAH_TOKEN_BUDGET \
  ZARAH_GLOBAL_TOKEN_BUDGET ZARAH_SERVER_URL ZARAH_SERVER_TOKEN \
  ZARAH_SYNC_ENABLED ZARAH_SYNC_TOKEN ZARAH_TIMEZONE

cd "$ROOT_DIR"

PACKAGES=(
  "./zarah/internal/uuidv7"
  "./zarah/internal/projectid"
  "./zarah/internal/memory"
  "./zarah/internal/index"
  "./zarah/internal/spool"
)

FAILED=0
for pkg in "${PACKAGES[@]}"; do
  go test -coverprofile="$TMP_DIR/cover.out" "$pkg" >/dev/null
  pct="$(go tool cover -func="$TMP_DIR/cover.out" | awk '/^total:/ {gsub(/%/, "", $3); print $3}')"
  echo "$pkg: ${pct}%"
  if ! awk -v pct="$pct" -v min="$MIN_COVERAGE" 'BEGIN { exit !(pct + 0 >= min + 0) }'; then
    echo "error: $pkg coverage ${pct}% is below ${MIN_COVERAGE}%" >&2
    FAILED=1
  fi
done

if [ "$FAILED" -ne 0 ]; then
  exit 1
fi
