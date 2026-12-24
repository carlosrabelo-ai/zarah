#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
DIST_DIR="$ROOT_DIR/dist"

usage() {
  cat <<'EOF'
Usage:
  make deploy HOST=<ip-or-host>
  HOST=<ip-or-host> ./.make/deploy.sh
  ./.make/deploy.sh <ip-or-host>

Install or upgrade zarah-server on a remote Debian/Ubuntu host using a .deb package.

Environment variables:
  HOST      Target host IP or hostname (required unless passed as $1)
  SSH_USER  Optional SSH user (defaults to ~/.ssh/config or current user)
  SSH_PORT  Optional SSH port
  SSH_OPTS  Optional extra SSH options (space-separated)
  BUILD     1 to build and package before deploying (default: 1), 0 to reuse dist/
  DEB       Explicit path to a zarah-server_*.deb file (implies BUILD=0)
  LISTEN    Optional ZARAH_LISTEN override for /etc/zarah/server.env (e.g. 10.8.0.1:7842)
  WEB       Optional --web toggle: 1 to enable, 0 to disable, empty to preserve
  DRY_RUN   1 to inspect remote host and plan without copying or installing

Examples:
  # First install on a VPN host with Web console enabled
  make deploy HOST=10.8.0.1 LISTEN=10.8.0.1:7842 WEB=1

  # Routine upgrade preserving /etc/zarah/server.env
  make deploy HOST=10.8.0.1

  # Upgrade reusing an already built .deb
  make deploy HOST=10.8.0.1 BUILD=0

  # Dry run with custom SSH user and port
  make deploy HOST=10.8.0.1 SSH_USER=admin SSH_PORT=2222 DRY_RUN=1
EOF
}

if [ "${1:-}" = "-h" ] || [ "${1:-}" = "--help" ]; then
  usage
  exit 0
fi

HOST="${HOST:-${1:-}}"
if [ -z "$HOST" ]; then
  echo "error: HOST is required (set HOST=<ip-or-host> or pass it as the first argument)" >&2
  usage >&2
  exit 2
fi

SSH_USER="${SSH_USER:-}"
SSH_PORT="${SSH_PORT:-}"
SSH_OPTS="${SSH_OPTS:-}"
BUILD="${BUILD:-1}"
DEB="${DEB:-}"
LISTEN="${LISTEN:-}"
WEB="${WEB:-}"
DRY_RUN="${DRY_RUN:-0}"

case "$BUILD" in
  0|1) ;;
  *)
    echo "error: BUILD must be 0 or 1 (got: $BUILD)" >&2
    exit 2
    ;;
esac

case "$DRY_RUN" in
  0|1) ;;
  *)
    echo "error: DRY_RUN must be 0 or 1 (got: $DRY_RUN)" >&2
    exit 2
    ;;
esac

case "$WEB" in
  ""|0|1) ;;
  *)
    echo "error: WEB must be 0, 1, or empty (got: $WEB)" >&2
    exit 2
    ;;
esac

if [ -n "$LISTEN" ]; then
  case "$LISTEN" in
    *[[:space:]]*|"")
      echo "error: LISTEN must not contain whitespace (got: $LISTEN)" >&2
      exit 2
      ;;
    *:*) ;;
    *)
      echo "error: LISTEN must be in host:port format (got: $LISTEN)" >&2
      exit 2
      ;;
  esac
fi

if [ -n "$DEB" ]; then
  if [ ! -f "$DEB" ]; then
    echo "error: DEB file not found: $DEB" >&2
    exit 2
  fi
  BUILD=0
fi

for cmd in ssh scp; do
  if ! command -v "$cmd" >/dev/null 2>&1; then
    echo "error: required command not found: $cmd" >&2
    exit 1
  fi
done

TARGET="$HOST"
if [ -n "$SSH_USER" ]; then
  TARGET="${SSH_USER}@${HOST}"
fi

SSH_ARGS=()
SCP_ARGS=()
if [ -n "$SSH_PORT" ]; then
  SSH_ARGS+=(-p "$SSH_PORT")
  SCP_ARGS+=(-P "$SSH_PORT")
fi
if [ -n "$SSH_OPTS" ]; then
  # shellcheck disable=SC2206
  EXTRA_SSH_OPTS=($SSH_OPTS)
  SSH_ARGS+=("${EXTRA_SSH_OPTS[@]}")
  SCP_ARGS+=("${EXTRA_SSH_OPTS[@]}")
fi

echo "==> Probing remote host ${TARGET}..."
PROBE_OUT="$(ssh "${SSH_ARGS[@]}" "$TARGET" 'sh -s' <<'EOF'
set -eu
if command -v dpkg >/dev/null 2>&1; then
  arch="$(dpkg --print-architecture)"
else
  m="$(uname -m)"
  case "$m" in
    x86_64) arch="amd64" ;;
    aarch64|arm64) arch="arm64" ;;
    *) arch="$m" ;;
  esac
fi

srv_status="$(dpkg-query -W -f='${Status}' zarah-server 2>/dev/null || true)"
if [ "$srv_status" = "install ok installed" ]; then
  srv_ver="$(dpkg-query -W -f='${Version}' zarah-server 2>/dev/null || echo unknown)"
else
  srv_ver="none"
fi

cli_status="$(dpkg-query -W -f='${Status}' zarah 2>/dev/null || true)"
if [ "$cli_status" = "install ok installed" ]; then
  cli_installed="1"
else
  cli_installed="0"
fi

if [ "$(id -u)" -eq 0 ]; then
  priv="root"
elif command -v sudo >/dev/null 2>&1 && sudo -n true >/dev/null 2>&1; then
  priv="sudo_nopass"
elif command -v sudo >/dev/null 2>&1; then
  priv="sudo_pass"
else
  priv="no_priv"
fi

printf 'ARCH=%s\n' "$arch"
printf 'SRV_VER=%s\n' "$srv_ver"
printf 'CLI_INSTALLED=%s\n' "$cli_installed"
printf 'PRIV=%s\n' "$priv"
EOF
)"

REMOTE_ARCH=""
CURRENT_VER="none"
CLI_INSTALLED="0"
REMOTE_PRIV=""
while IFS='=' read -r k v; do
  case "$k" in
    ARCH) REMOTE_ARCH="$v" ;;
    SRV_VER) CURRENT_VER="$v" ;;
    CLI_INSTALLED) CLI_INSTALLED="$v" ;;
    PRIV) REMOTE_PRIV="$v" ;;
  esac
done <<<"$PROBE_OUT"

if [ -z "$REMOTE_ARCH" ]; then
  echo "error: failed to detect remote architecture on $TARGET" >&2
  exit 1
fi

if [ "$REMOTE_PRIV" = "no_priv" ]; then
  echo "error: remote user on $TARGET is neither root nor able to run sudo" >&2
  exit 1
fi

if [ "$BUILD" = "1" ]; then
  echo "==> Building and packaging zarah-server for linux/${REMOTE_ARCH}..."
  GOARCH="$REMOTE_ARCH" "$ROOT_DIR/.make/build-linux.sh"
  ARCH="$REMOTE_ARCH" "$ROOT_DIR/.make/package.sh"
fi

if [ -z "$DEB" ]; then
  DEB="$(ls -t "$DIST_DIR"/zarah-server_*_"${REMOTE_ARCH}".deb 2>/dev/null | head -n 1 || true)"
  if [ -z "$DEB" ]; then
    echo "error: no zarah-server .deb for arch ${REMOTE_ARCH} found in $DIST_DIR" >&2
    echo "hint:  run without BUILD=0 or build with GOARCH=${REMOTE_ARCH} make build-linux && ARCH=${REMOTE_ARCH} make package" >&2
    exit 1
  fi
fi

if command -v dpkg-deb >/dev/null 2>&1; then
  NEW_VER="$(dpkg-deb -f "$DEB" Version 2>/dev/null || basename "$DEB")"
else
  NEW_VER="$(basename "$DEB")"
fi

if [ "$CURRENT_VER" = "none" ]; then
  ACTION="install"
  echo "==> Plan: fresh install (none -> ${NEW_VER})"
else
  ACTION="upgrade"
  echo "==> Plan: upgrade/reinstall (${CURRENT_VER} -> ${NEW_VER})"
fi
echo "    Host:    ${TARGET} (${REMOTE_ARCH})"
echo "    Package: ${DEB}"
if [ "$CLI_INSTALLED" = "1" ]; then
  echo "    Note:    conflicting workstation package 'zarah' will be removed first"
fi
if [ -n "$LISTEN" ]; then
  echo "    Override: ZARAH_LISTEN=${LISTEN}"
fi
if [ -n "$WEB" ]; then
  if [ "$WEB" = "1" ]; then
    echo "    Override: enable --web in ZARAH_EXTRA_ARGS"
  else
    echo "    Override: disable --web in ZARAH_EXTRA_ARGS"
  fi
fi

if [ "$DRY_RUN" = "1" ]; then
  echo "==> DRY_RUN=1: stopping before upload and remote install."
  exit 0
fi

echo "==> Creating remote temporary file and uploading .deb..."
REMOTE_DEB="$(ssh "${SSH_ARGS[@]}" "$TARGET" 'mktemp /tmp/zarah-server.XXXXXX.deb')"
scp "${SCP_ARGS[@]}" "$DEB" "${TARGET}:${REMOTE_DEB}"

SSH_EXEC_ARGS=("${SSH_ARGS[@]}")
if [ "$REMOTE_PRIV" = "sudo_pass" ]; then
  SSH_EXEC_ARGS+=(-t)
fi

shquote() {
  printf "'%s'" "${1//\'/\'\\\'\'}"
}

echo "==> Installing package on ${TARGET}..."
# Build a safe POSIX script with strictly single-quoted arguments.
REMOTE_CMD=$(cat <<EOF
set -eu
REMOTE_DEB=$(shquote "$REMOTE_DEB")
CLI_INSTALLED=$(shquote "$CLI_INSTALLED")
LISTEN=$(shquote "$LISTEN")
WEB=$(shquote "$WEB")
EOF
cat <<'EOF'
cleanup() {
  rm -f "$REMOTE_DEB"
}
trap cleanup EXIT

if [ "$(id -u)" -eq 0 ]; then
  SUDO=""
else
  SUDO="sudo"
fi

if [ "$CLI_INSTALLED" = "1" ]; then
  echo "Removing conflicting package: zarah"
  $SUDO dpkg -r zarah
fi

DEBIAN_FRONTEND=noninteractive $SUDO dpkg -i --force-confdef --force-confold "$REMOTE_DEB"

if [ -n "$LISTEN" ] || [ -n "$WEB" ]; then
  $SUDO env LISTEN="$LISTEN" WEB="$WEB" sh -c '
    set -eu
    ENV_FILE="/etc/zarah/server.env"
    if [ ! -f "$ENV_FILE" ]; then
      echo "error: missing $ENV_FILE" >&2
      exit 1
    fi
    OLD_UMASK="$(umask)"
    umask 077
    TMP_ENV="$(mktemp /etc/zarah/.server.env.XXXXXX)"
    saw_listen=0
    saw_extra=0
    while IFS= read -r line || [ -n "$line" ]; do
      case "$line" in
        ZARAH_LISTEN=*)
          saw_listen=1
          if [ -n "$LISTEN" ]; then
            printf "ZARAH_LISTEN=%s\n" "$LISTEN"
          else
            printf "%s\n" "$line"
          fi
          ;;
        ZARAH_EXTRA_ARGS=*)
          saw_extra=1
          if [ -n "$WEB" ]; then
            squote="$(printf '\047')"
            cur="${line#ZARAH_EXTRA_ARGS=}"
            cur="${cur#\"}"
            cur="${cur%\"}"
            cur="${cur#"$squote"}"
            cur="${cur%"$squote"}"
            next=""
            for tok in $cur; do
              if [ "$tok" = "--web" ]; then
                continue
              fi
              if [ -z "$next" ]; then
                next="$tok"
              else
                next="$next $tok"
              fi
            done
            if [ "$WEB" = "1" ]; then
              if [ -z "$next" ]; then
                next="--web"
              else
                next="$next --web"
              fi
            fi
            printf "ZARAH_EXTRA_ARGS=\"%s\"\n" "$next"
          else
            printf "%s\n" "$line"
          fi
          ;;
        *)
          printf "%s\n" "$line"
          ;;
      esac
    done < "$ENV_FILE" > "$TMP_ENV"
    if [ -n "$LISTEN" ] && [ "$saw_listen" -eq 0 ]; then
      printf "ZARAH_LISTEN=%s\n" "$LISTEN" >> "$TMP_ENV"
    fi
    if [ -n "$WEB" ] && [ "$saw_extra" -eq 0 ]; then
      if [ "$WEB" = "1" ]; then
        printf "ZARAH_EXTRA_ARGS=\"--web\"\n" >> "$TMP_ENV"
      else
        printf "ZARAH_EXTRA_ARGS=\"\"\n" >> "$TMP_ENV"
      fi
    fi
    chmod 0600 "$TMP_ENV"
    mv -f "$TMP_ENV" "$ENV_FILE"
    umask "$OLD_UMASK"
  '
  if [ -d /run/systemd/system ] && command -v systemctl >/dev/null 2>&1; then
    $SUDO systemctl restart zarah.service
  fi
fi

INSTALLED_VER="$(dpkg-query -W -f='${Version}' zarah-server)"
echo "Installed version: $INSTALLED_VER"

if [ -d /run/systemd/system ] && command -v systemctl >/dev/null 2>&1; then
  SVC_STATE="$($SUDO systemctl is-active zarah.service || true)"
  echo "Service status: $SVC_STATE"
  if [ "$SVC_STATE" != "active" ]; then
    echo "error: zarah.service is not active (state: $SVC_STATE)" >&2
    $SUDO systemctl status zarah.service --no-pager -n 20 >&2 || true
    exit 1
  fi
fi

if command -v curl >/dev/null 2>&1; then
  squote="$(printf '\047')"
  ENV_LISTEN="$($SUDO sh -c 'grep -m1 "^ZARAH_LISTEN=" /etc/zarah/server.env 2>/dev/null | cut -d= -f2-' || true)"
  ENV_LISTEN="${ENV_LISTEN#\"}"
  ENV_LISTEN="${ENV_LISTEN%\"}"
  ENV_LISTEN="${ENV_LISTEN#"$squote"}"
  ENV_LISTEN="${ENV_LISTEN%"$squote"}"
  case "$ENV_LISTEN" in
    "") CHECK_ADDR="127.0.0.1:7842" ;;
    :*) CHECK_ADDR="127.0.0.1${ENV_LISTEN}" ;;
    0.0.0.0:*) CHECK_ADDR="127.0.0.1:${ENV_LISTEN#0.0.0.0:}" ;;
    "[::]:"*) CHECK_ADDR="[::1]:${ENV_LISTEN#\[::\]:}" ;;
    *) CHECK_ADDR="$ENV_LISTEN" ;;
  esac
  i=0
  healthy=0
  while [ "$i" -lt 5 ]; do
    if curl -sf --max-time 2 "http://${CHECK_ADDR}/v1/health" >/dev/null 2>&1; then
      healthy=1
      break
    fi
    i=$((i + 1))
    sleep 1
  done
  if [ "$healthy" -eq 1 ]; then
    echo "Health check OK: http://${CHECK_ADDR}/v1/health"
  else
    echo "warning: health check did not respond at http://${CHECK_ADDR}/v1/health" >&2
  fi
fi
EOF
)

ssh "${SSH_EXEC_ARGS[@]}" "$TARGET" "sh -c $(shquote "$REMOTE_CMD")"

echo "==> Done (${ACTION}: ${CURRENT_VER} -> ${NEW_VER})."
if [ "$ACTION" = "install" ]; then
  echo "    To read the auto-generated bearer token (never printed here), run:"
  echo "      ssh ${TARGET} \"sudo grep '^ZARAH_SERVER_TOKEN=' /etc/zarah/server.env\""
fi
