#!/usr/bin/env bash
set -euo pipefail

BINARY_NAME="${BINARY_NAME:-zarah}"
CMD_PATH="./zarah/cmd/zarah"
ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
TARGET_DIR="${TARGET_DIR:-$ROOT_DIR/target}"

mkdir -p "$TARGET_DIR/debug"
cd "$ROOT_DIR"
go build -gcflags="all=-N -l" -o "$TARGET_DIR/debug/$BINARY_NAME" "$CMD_PATH"
echo "Debug binary ready at: $TARGET_DIR/debug/$BINARY_NAME"
