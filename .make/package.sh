#!/usr/bin/env bash
set -euo pipefail

BINARY_NAME="${BINARY_NAME:-zarah}"
PACKAGE_NAME="${PACKAGE_NAME:-$BINARY_NAME}"
SERVER_PACKAGE_NAME="${SERVER_PACKAGE_NAME:-${PACKAGE_NAME}-server}"
ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
TARGET_DIR="${TARGET_DIR:-$ROOT_DIR/target}"
SRC="$TARGET_DIR/release/$BINARY_NAME"
DIST_DIR="$ROOT_DIR/dist"
STAGE="$DIST_DIR/deb-root"
SERVER_STAGE="$DIST_DIR/deb-server-root"

if [ -z "${VERSION:-}" ]; then
  TAG="$(git -C "$ROOT_DIR" describe --tags --abbrev=0 2>/dev/null || true)"
  if [ -n "$TAG" ]; then
    VERSION="$(git -C "$ROOT_DIR" describe --tags --always --dirty 2>/dev/null || echo 0.1.0)"
    VERSION="${VERSION#v}"
  else
    COUNT="$(git -C "$ROOT_DIR" rev-list --count HEAD 2>/dev/null || echo 0)"
    HASH="$(git -C "$ROOT_DIR" rev-parse --short HEAD 2>/dev/null || echo unknown)"
    DIRTY=""
    if [ -n "$(git -C "$ROOT_DIR" status --porcelain 2>/dev/null)" ]; then
      DIRTY=".dirty"
    fi
    VERSION="0.1.0+git.${COUNT}.${HASH}${DIRTY}"
  fi
else
  VERSION="${VERSION#v}"
fi
case "$VERSION" in
  [0-9]*) ;;
  *) VERSION="0.1.0+git.${VERSION}" ;;
esac
ARCH="${ARCH:-$(dpkg --print-architecture 2>/dev/null || echo amd64)}"
MAINTAINER="${MAINTAINER:-$(git -C "$ROOT_DIR" config user.email 2>/dev/null || echo unknown@localhost)}"
MAINTAINER_NAME="${MAINTAINER_NAME:-$(git -C "$ROOT_DIR" config user.name 2>/dev/null || echo Unknown)}"
DESCRIPTION="${DESCRIPTION:-Persistent file-first Markdown memory system for coding agents}"
SERVER_DESCRIPTION="${SERVER_DESCRIPTION:-Self-contained systemd sync server for zarah persistent memory}"

if [ ! -x "$SRC" ]; then
  echo "error: missing binary: $SRC" >&2
  echo "hint:  run make build-linux first" >&2
  exit 1
fi

if ! command -v dpkg-deb >/dev/null 2>&1; then
  echo "error: dpkg-deb not found (install dpkg)" >&2
  exit 1
fi

mkdir -p "$DIST_DIR"

# --- 1. Workstation / CLI package (zarah) ---
rm -rf "$STAGE"
install -D -m 755 "$SRC" "$STAGE/usr/bin/$BINARY_NAME"
mkdir -p "$STAGE/DEBIAN"
chmod 0755 "$STAGE" "$STAGE/usr" "$STAGE/usr/bin" "$STAGE/DEBIAN"

cat >"$STAGE/DEBIAN/control" <<EOF
Package: ${PACKAGE_NAME}
Version: ${VERSION}
Section: utils
Priority: optional
Architecture: ${ARCH}
Maintainer: ${MAINTAINER_NAME} <${MAINTAINER}>
Description: ${DESCRIPTION}
EOF
chmod 0644 "$STAGE/DEBIAN/control"

OUT="${DIST_DIR}/${PACKAGE_NAME}_${VERSION}_${ARCH}.deb"
dpkg-deb --root-owner-group --build "$STAGE" "$OUT"
rm -rf "$STAGE"

# --- 2. Self-contained server daemon package (zarah-server) ---
rm -rf "$SERVER_STAGE"
install -D -m 755 "$SRC" "$SERVER_STAGE/usr/bin/$BINARY_NAME"
mkdir -p "$SERVER_STAGE/lib/systemd/system" "$SERVER_STAGE/etc/zarah" "$SERVER_STAGE/DEBIAN"
chmod 0755 "$SERVER_STAGE" "$SERVER_STAGE/etc" "$SERVER_STAGE/etc/zarah" "$SERVER_STAGE/lib" "$SERVER_STAGE/lib/systemd" "$SERVER_STAGE/lib/systemd/system" "$SERVER_STAGE/usr" "$SERVER_STAGE/usr/bin" "$SERVER_STAGE/DEBIAN"

cat >"$SERVER_STAGE/lib/systemd/system/zarah.service" <<'EOF'
[Unit]
Description=zarah persistent memory sync server
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=zarah
Group=zarah
EnvironmentFile=/etc/zarah/server.env
ExecStart=/usr/bin/zarah serve --listen ${ZARAH_LISTEN} --data-dir ${ZARAH_DATA_DIR} --commit-interval ${ZARAH_COMMIT_INTERVAL} $ZARAH_EXTRA_ARGS
Restart=on-failure
RestartSec=5
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=strict
ProtectHome=true
ReadWritePaths=/var/lib/zarah

[Install]
WantedBy=multi-user.target
EOF
chmod 0644 "$SERVER_STAGE/lib/systemd/system/zarah.service"

cat >"$SERVER_STAGE/etc/zarah/server.env" <<'EOF'
# Bind locally by default. Change to a VPN interface IP (for example 10.8.0.1:7842)
# or front with a TLS reverse proxy before exposing beyond localhost.
ZARAH_LISTEN=127.0.0.1:7842
# If ZARAH_DATA_DIR is changed, update ReadWritePaths in zarah.service (or a systemd drop-in).
ZARAH_DATA_DIR=/var/lib/zarah
ZARAH_COMMIT_INTERVAL=30
# Add --web to enable the optional read-only Web console at /zarah/,
# and optionally --timezone <IANA> (or set ZARAH_TIMEZONE below) for display timestamps.
# ZARAH_TIMEZONE=America/Sao_Paulo
ZARAH_EXTRA_ARGS=
ZARAH_SERVER_TOKEN=
EOF
chmod 0600 "$SERVER_STAGE/etc/zarah/server.env"

cat >"$SERVER_STAGE/DEBIAN/conffiles" <<'EOF'
/etc/zarah/server.env
EOF
chmod 0644 "$SERVER_STAGE/DEBIAN/conffiles"

cat >"$SERVER_STAGE/DEBIAN/control" <<EOF
Package: ${SERVER_PACKAGE_NAME}
Version: ${VERSION}
Section: utils
Priority: optional
Architecture: ${ARCH}
Conflicts: ${PACKAGE_NAME}
Replaces: ${PACKAGE_NAME}
Recommends: git
Maintainer: ${MAINTAINER_NAME} <${MAINTAINER}>
Description: ${SERVER_DESCRIPTION}
EOF
chmod 0644 "$SERVER_STAGE/DEBIAN/control"

cat >"$SERVER_STAGE/DEBIAN/postinst" <<'EOF'
#!/bin/sh
set -e

if ! id -u zarah >/dev/null 2>&1; then
  useradd --system --home-dir /var/lib/zarah --shell /usr/sbin/nologin --user-group zarah
fi

mkdir -p /var/lib/zarah
chown zarah:zarah /var/lib/zarah
chmod 0750 /var/lib/zarah

if [ -f /etc/zarah/server.env ]; then
  chmod 0600 /etc/zarah/server.env
  if grep -qE '^ZARAH_SERVER_TOKEN=[[:space:]]*$' /etc/zarah/server.env; then
    if command -v openssl >/dev/null 2>&1; then
      TOKEN="$(openssl rand -hex 32)"
    else
      TOKEN="$(od -An -N32 -tx1 /dev/urandom | tr -d ' \n')"
    fi
    OLD_UMASK="$(umask)"
    umask 077
    TMP_ENV="$(mktemp /etc/zarah/.server.env.XXXXXX)"
    while IFS= read -r line || [ -n "$line" ]; do
      case "$line" in
        ZARAH_SERVER_TOKEN=*)
          if [ -z "$(printf '%s' "${line#ZARAH_SERVER_TOKEN=}" | tr -d '[:space:]')" ]; then
            printf 'ZARAH_SERVER_TOKEN=%s\n' "$TOKEN"
          else
            printf '%s\n' "$line"
          fi
          ;;
        *)
          printf '%s\n' "$line"
          ;;
      esac
    done < /etc/zarah/server.env > "$TMP_ENV"
    chmod 0600 "$TMP_ENV"
    mv -f "$TMP_ENV" /etc/zarah/server.env
    umask "$OLD_UMASK"
    unset TOKEN
  fi
fi

if [ -d /run/systemd/system ] && command -v systemctl >/dev/null 2>&1; then
  systemctl daemon-reload
  systemctl enable zarah.service >/dev/null 2>&1 || true
  systemctl restart zarah.service
fi
EOF
chmod 0755 "$SERVER_STAGE/DEBIAN/postinst"

cat >"$SERVER_STAGE/DEBIAN/prerm" <<'EOF'
#!/bin/sh
set -e

if [ "$1" = "remove" ] && [ -d /run/systemd/system ] && command -v systemctl >/dev/null 2>&1; then
  systemctl stop zarah.service >/dev/null 2>&1 || true
  systemctl disable zarah.service >/dev/null 2>&1 || true
fi
EOF
chmod 0755 "$SERVER_STAGE/DEBIAN/prerm"

cat >"$SERVER_STAGE/DEBIAN/postrm" <<'EOF'
#!/bin/sh
set -e

if [ -d /run/systemd/system ] && command -v systemctl >/dev/null 2>&1; then
  systemctl daemon-reload >/dev/null 2>&1 || true
fi

if [ "$1" = "purge" ]; then
  rm -f /etc/zarah/server.env
  rmdir /etc/zarah 2>/dev/null || true
fi
EOF
chmod 0755 "$SERVER_STAGE/DEBIAN/postrm"

SERVER_OUT="${DIST_DIR}/${SERVER_PACKAGE_NAME}_${VERSION}_${ARCH}.deb"
dpkg-deb --root-owner-group --build "$SERVER_STAGE" "$SERVER_OUT"
rm -rf "$SERVER_STAGE"

echo "Package ready: $OUT"
echo "Server package ready: $SERVER_OUT"
echo "Install workstation package manually with: sudo dpkg -i $OUT"
echo "Install server package manually with: sudo dpkg -i $SERVER_OUT"
