#!/usr/bin/env bash
set -euo pipefail

BINARY_NAME="${BINARY_NAME:-zarah}"
CMD_PATH="./zarah/cmd/zarah"
ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
TARGET_DIR="${TARGET_DIR:-$ROOT_DIR/target}"
VERSION="$(git -C "$ROOT_DIR" describe --tags --always --dirty 2>/dev/null || echo dev)"
LDFLAGS="-s -w -X main.version=$VERSION"

mkdir -p "$TARGET_DIR/release"
cd "$ROOT_DIR"
CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="$LDFLAGS" -o "$TARGET_DIR/release/$BINARY_NAME" "$CMD_PATH"
echo "Release binary ready at: $TARGET_DIR/release/$BINARY_NAME"
