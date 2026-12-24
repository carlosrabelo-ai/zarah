#!/usr/bin/env bash
set -euo pipefail

BINARY_NAME="${BINARY_NAME:-zarah}"
PACKAGE_NAME="${PACKAGE_NAME:-$BINARY_NAME}"

if ! dpkg-query -W -f='${Status}' "$PACKAGE_NAME" 2>/dev/null | grep -q 'install ok installed'; then
  echo "Not installed: $PACKAGE_NAME"
  exit 0
fi

SUDO=""
[ "$(id -u)" -eq 0 ] || SUDO="sudo"

echo "Removing $PACKAGE_NAME..."
$SUDO dpkg -r "$PACKAGE_NAME"
