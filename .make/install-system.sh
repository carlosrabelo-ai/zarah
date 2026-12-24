#!/usr/bin/env bash
set -euo pipefail

BINARY_NAME="${BINARY_NAME:-zarah}"
PACKAGE_NAME="${PACKAGE_NAME:-$BINARY_NAME}"
ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
DIST_DIR="$ROOT_DIR/dist"

DEB="$(ls -t "$DIST_DIR/${PACKAGE_NAME}"_*.deb 2>/dev/null | head -n 1 || true)"
if [ -z "$DEB" ]; then
  echo "error: no .deb for $PACKAGE_NAME in $DIST_DIR" >&2
  echo "hint:  run make build-linux && make package first" >&2
  exit 1
fi

SUDO=""
[ "$(id -u)" -eq 0 ] || SUDO="sudo"

echo "Installing $DEB..."
$SUDO dpkg -i "$DEB"
