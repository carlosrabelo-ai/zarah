# 002 — Test infrastructure

- Status: `done`
- Depends on: `001`

## Goal

Provide the canonical root `Makefile`, executable `.make/*.sh` automation scripts, dual Debian `.deb` packaging, remote deployment script, and GitHub Actions CI workflow enforcing `make quality` and core ≥ 80% coverage.

## Invariants

From [000-constitution.md](000-constitution.md):

- Single `Makefile` at repository root; no secondary Makefiles.
- Line 1 is `MAKEFLAGS += --no-print-directory`; line 3 is `.DEFAULT_GOAL := help`.
- Single alphabetical `.PHONY` line; zero target aliases (no `deb`, `format`, `tests`, or `all`).
- No `build-windows` target or `.make/build-windows.sh` script (`windows: false` in `.skeleton.yaml`).
- Every `.make/*.sh` script starts with `#!/usr/bin/env bash`, sets `set -euo pipefail`, and has mode `0755`.
- `build` produces `target/debug/zarah`; `build-linux` produces static `CGO_ENABLED=0` `target/release/zarah`.
- `install`, `uninstall`, `install-system`, `uninstall-system`, and `package` never declare a build target dependency; they consume an existing `target/release/zarah` and error with a hint to run `make build-linux` first.
- `install-system` and `uninstall-system` copy/remove `target/release/zarah` directly in `/usr/local/bin` (`sudo` only if needed; never invoke `dpkg`).
- `.deb` install/remove is always manual via `sudo dpkg -i` / `sudo dpkg -r`.

## Behavior

### Root `Makefile`

- `.PHONY: build build-linux clean deploy fmt help install install-system lint package quality test uninstall uninstall-system`
- `BINARY_NAME := zarah` (exported).
- `help`: `grep+awk` self-documenting target reading inline `##` descriptions.
- `build`: delegates to `./.make/build.sh`.
- `build-linux`: delegates to `./.make/build-linux.sh`.
- `test`: delegates to `./.make/test.sh`.
- `lint`: runs `go vet ./...`.
- `fmt`: runs `go fmt ./...`.
- `quality: fmt lint test`: meta-target executing formatting, vetting, and full test suite.
- `clean`: delegates to `./.make/clean.sh`.
- `install` / `uninstall`: delegate to `./.make/install.sh` and `./.make/uninstall.sh`.
- `install-system` / `uninstall-system`: delegate to `./.make/install-system.sh` and `./.make/uninstall-system.sh`.
- `package`: delegates to `./.make/package.sh`.
- `deploy`: delegates to `./.make/deploy.sh` forwarding `HOST`, `SSH_USER`, `SSH_PORT`, `SSH_OPTS`, `BUILD`, `DEB`, `LISTEN`, `WEB`, and `DRY_RUN`.

### Automation scripts (`.make/*.sh`)

- `build.sh`: compiles `./zarah/cmd/zarah` with `-gcflags="all=-N -l"` to `target/debug/zarah`.
- `build-linux.sh`: builds static `CGO_ENABLED=0 GOOS=linux` binary with `-trimpath -ldflags="-s -w -X main.version=$VERSION"` (derived from `git describe --tags --always --dirty`) to `target/release/zarah`.
- `test.sh`: creates a temporary `XDG_CONFIG_HOME` / `XDG_DATA_HOME`, exports `ZARAH_NO_SSH_CONFIG=1`, unsets `ZARAH_CONFIG`, `ZARAH_DATA_DIR`, `ZARAH_MACHINE_ID`, `ZARAH_TOKEN_BUDGET`, `ZARAH_GLOBAL_TOKEN_BUDGET`, `ZARAH_SERVER_URL`, `ZARAH_SERVER_TOKEN`, `ZARAH_SYNC_ENABLED`, `ZARAH_SYNC_TOKEN`, and runs `go test -v ./...`.
- `check-coverage.sh`: runs `go test -coverprofile` under the same isolated environment on the five core packages (`uuidv7`, `projectid`, `memory`, `index`, `spool`) and exits non-zero if any falls below `80.0%`.
- `clean.sh`: runs `go clean` and removes `target/` and `dist/`.
- `install.sh` / `uninstall.sh`: manage `~/.local/bin/zarah` (or `$PREFIX/bin/zarah`), honoring `SUDO_USER` home when run under `sudo` and installing with `install -D -m 755`.
- `install-system.sh` / `uninstall-system.sh`: copy/remove `target/release/zarah` at `/usr/local/bin/zarah`, invoking `sudo` only when neither root nor writable.
- `package.sh`: derives monotonic Debian version (`0.1.0+git.<count>.<short-sha>[.dirty]` when untagged, stripping leading `v` on tags) and builds two `.deb` archives in `dist/`:
  1. `zarah_<version>_<arch>.deb`: workstation CLI staged at `/usr/bin/zarah`.
  2. `zarah-server_<version>_<arch>.deb`: conflicts/replaces `zarah`, recommends `git`, stages `/usr/bin/zarah`, hardened `/lib/systemd/system/zarah.service` (`User=zarah`, `Group=zarah`, `NoNewPrivileges=true`, `PrivateTmp=true`, `ProtectSystem=strict`, `ProtectHome=true`, `ReadWritePaths=/var/lib/zarah`), `/etc/zarah/server.env` (`0600`, conffile, default `ZARAH_LISTEN=127.0.0.1:7842`, `ZARAH_DATA_DIR=/var/lib/zarah`, `ZARAH_COMMIT_INTERVAL=30`, `ZARAH_EXTRA_ARGS=`, empty `ZARAH_SERVER_TOKEN`), and `postinst`/`prerm`/`postrm` maintainer scripts that create the `zarah` system user, generate a 64-hex-char bearer token when empty without overwriting existing tokens, and manage `zarah.service`.
- `deploy.sh`: installs or upgrades `zarah-server` on a remote Debian/Ubuntu host via SSH/SCP, probing architecture/version/privileges, optionally building/packaging for remote arch, supporting `DRY_RUN=1`, `BUILD=0`, `DEB=`, `LISTEN=`, and `WEB=0|1`, removing conflicting `zarah` CLI package when present, preserving existing `/etc/zarah/server.env` via `--force-confdef --force-confold`, verifying `zarah.service` is `active`, and probing `/v1/health`.

### Continuous integration (`.github/workflows/ci.yml`)

- Triggers on `push` (`master`, `main`, tags `v*`) and `pull_request` with `permissions: contents: read`.
- Steps on `ubuntu-latest` using `go-version-file: go.mod`: `test -z "$(gofmt -l zarah/)"`, `make quality`, isolated `go test -race ./...`, `./.make/check-coverage.sh`, `make build-linux && make package`, and `dpkg-deb --info` verification for both `dist/zarah_*_amd64.deb` and `dist/zarah-server_*_amd64.deb`.

## Acceptance

- `make help` lists all canonical targets without aliases (`deb`, `format`, `tests`, `all`, `build-windows` absent).
- `make quality` exits `0` (runs `fmt`, `lint`, and isolated `test`).
- `make build` creates `target/debug/zarah`; `make build-linux` creates static `target/release/zarah`.
- `make package` creates both `dist/zarah_*_<arch>.deb` and `dist/zarah-server_*_<arch>.deb` containing `/usr/bin/zarah`.
- `./.make/check-coverage.sh` reports ≥ `80.0%` on `uuidv7`, `projectid`, `memory`, `index`, and `spool` and exits `0`.
- `./.make/deploy.sh --help` prints usage and exits `0`.
- `.github/workflows/ci.yml` executes formatting, quality, race, coverage, release build, and `.deb` verification checks.

## Out of scope

- Product features and Go domain packages (`003`–`014`).
- Full bilingual documentation of build targets (`015`).

## Tasks

- [x] 002.1 Create root Makefile — implement canonical `Makefile` with `MAKEFLAGS`, `.DEFAULT_GOAL := help`, single alphabetical `.PHONY`, `grep+awk` help, and `quality: fmt lint test`.
- [x] 002.2 Implement build, clean, and test scripts — add `.make/build.sh`, `.make/build-linux.sh`, `.make/clean.sh`, and isolated `.make/test.sh` (`0755`).
- [x] 002.3 Implement install and uninstall scripts — add `.make/install.sh`, `.make/uninstall.sh`, `.make/install-system.sh`, and `.make/uninstall-system.sh` consuming `target/release/zarah`.
- [x] 002.4 Implement dual Debian packaging — add `.make/package.sh` building `zarah` and hardened systemd `zarah-server` `.deb` archives in `dist/`.
- [x] 002.5 Implement remote deploy helper — add `.make/deploy.sh` for safe SSH/SCP `zarah-server` installation and upgrade with `DRY_RUN`, `LISTEN`, and `WEB` controls.
- [x] 002.6 Implement coverage gate and CI workflow — add `.make/check-coverage.sh` (≥ 80% core gate) and `.github/workflows/ci.yml`.
