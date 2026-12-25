#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"

TEST_XDG_ROOT="$(mktemp -d)"
trap 'rm -rf "$TEST_XDG_ROOT"' EXIT
export XDG_CONFIG_HOME="$TEST_XDG_ROOT/config"
export XDG_DATA_HOME="$TEST_XDG_ROOT/data"
export ZARAH_NO_SSH_CONFIG=1
unset ZARAH_CONFIG ZARAH_DATA_DIR ZARAH_MACHINE_ID ZARAH_TOKEN_BUDGET \
  ZARAH_GLOBAL_TOKEN_BUDGET ZARAH_SERVER_URL ZARAH_SERVER_TOKEN \
  ZARAH_SYNC_ENABLED ZARAH_SYNC_TOKEN

cd "$ROOT_DIR"
go test -v ./...
