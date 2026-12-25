# 002 — Test infrastructure

- Status: `done`
- Depends on: `001`

## Goal

Provide the canonical root `Makefile`, executable `.make/*.sh` automation scripts, Debian `.deb` packaging workflow, and automated `make quality` gate running formatting, vetting, and tests.

## Invariants

From [000-constitution.md](000-constitution.md):

- Single `Makefile` at repository root; no secondary Makefiles.
- Line 1 is `MAKEFLAGS += --no-print-directory`; line 3 is `.DEFAULT_GOAL := help`.
- Single alphabetical `.PHONY` line; no target aliases (no `deb`, `format`, `tests`, or `all`).
- No `build-windows` target or `.make/build-windows.sh` script.
- Every `.make/*.sh` script starts with `#!/usr/bin/env bash` and `set -euo pipefail`, and has mode `0755`.
- `build` writes the debug binary to `target/debug/zarah`; `build-linux` writes the static `CGO_ENABLED=0` release binary to `target/release/zarah`.
- `install`, `package`, and `install-system` never declare build dependencies; they consume the already-built artifact and fail with a clear `hint:` message if missing.
- System-wide copy installation (`make install-system` / `make uninstall-system`) copies/removes `target/release/zarah` directly in `/usr/local/bin` (`sudo` only if needed, no `SYSTEM=1`). Debian `.deb` packages in `dist/` (binary staged at `/usr/bin/zarah`) are installed and removed manually via `sudo dpkg -i` / `sudo dpkg -r`.
- `quality` runs `fmt`, `lint`, and `test` so automated loops never skip tests.

## Behavior

### Root `Makefile`

```makefile
MAKEFLAGS += --no-print-directory

.DEFAULT_GOAL := help

.PHONY: build build-linux clean deploy fmt help install install-system lint package quality test uninstall uninstall-system

BINARY_NAME := zarah

export BINARY_NAME

help: ## Show available targets
	@echo "zarah - Available targets"
	@echo ""
	@grep -hE '^[a-zA-Z_-]+:.*## ' $(MAKEFILE_LIST) \
		| sort \
		| awk 'BEGIN {FS = ":.*## "} {printf "  %-18s %s\n", $$1, $$2}'

build: ## Debug build into target/debug/
	@./.make/build.sh

build-linux: ## Release build for Linux into target/release/
	@./.make/build-linux.sh

test: ## Run tests
	@./.make/test.sh

lint: ## Run linter
	@go vet ./...

fmt: ## Format code
	@go fmt ./...

quality: fmt lint test ## Run all quality checks

clean: ## Remove build artifacts
	@./.make/clean.sh

deploy: ## Deploy or upgrade zarah-server .deb to HOST=<ip>
	@./.make/deploy.sh

install: ## Install to ~/.local/bin (requires prior make build-linux)
	@./.make/install.sh

uninstall: ## Remove from ~/.local/bin (sudo only if needed)
	@./.make/uninstall.sh

package: ## Build .deb packages into dist/ (requires prior make build-linux)
	@./.make/package.sh

install-system: ## Install to /usr/local/bin (requires prior make build-linux)
	@./.make/install-system.sh

uninstall-system: ## Remove from /usr/local/bin
	@./.make/uninstall-system.sh
```

### Automation scripts (`.make/`)

All ten scripts are executable (`chmod +x .make/*.sh`):

1. **`.make/build.sh`**: Builds debug binary with `-gcflags="all=-N -l"` into `${TARGET_DIR:-$ROOT_DIR/target}/debug/zarah` from `./zarah/cmd/zarah`.
2. **`.make/build-linux.sh`**: Computes `VERSION="$(git -C "$ROOT_DIR" describe --tags --always --dirty 2>/dev/null || echo dev)"`, builds static Linux release binary with `CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w -X main.version=$VERSION"` into `${TARGET_DIR:-$ROOT_DIR/target}/release/zarah` from `./zarah/cmd/zarah`.
3. **`.make/test.sh`**: Runs `cd "$ROOT_DIR" && go test -v ./...`. Compatible with `CGO_ENABLED=0` (does not require `-race`/CGo).
4. **`.make/clean.sh`**: Runs `cd "$ROOT_DIR" && go clean && rm -rf "$ROOT_DIR/target" "$ROOT_DIR/dist"`.
5. **`.make/install.sh`**: Reads `SRC="$TARGET_DIR/release/$BINARY_NAME"`. If missing/non-executable, prints:
   ```text
   error: missing binary: <SRC>
   hint:  run make build-linux first
   ```
   and exits `1`. Resolves destination `${PREFIX%/}/bin` when `PREFIX` is set, else invoking user's `~/.local/bin` (honoring `SUDO_USER` via `getent passwd`). Copies with `install -D -m 755` (running `sudo -u "$SUDO_USER"` when invoked under `sudo` for a user-home path, or escalating with `sudo` only if destination is not writable).
6. **`.make/uninstall.sh`**: Removes `${PREFIX%/}/bin/$BINARY_NAME` (when `PREFIX` is set) or invoking user's `~/.local/bin/$BINARY_NAME`. Escalates with `sudo rm -f` only if the parent directory is not writable. Prints `Not installed (checked: <path>)` and exits `0` when absent.
7. **`.make/package.sh`**: Checks `SRC="$TARGET_DIR/release/$BINARY_NAME"` (exits `1` with `hint:  run make build-linux first` if missing) and `command -v dpkg-deb` (exits `1` with `error: dpkg-deb not found (install dpkg)` if missing). Computes a monotonic Debian `VERSION` (`git describe --tags` stripped of leading `v` when tagged, otherwise `0.1.0+git.<commit-count>.<short-hash>[.dirty]`; manual non-digit overrides are prefixed with `0.1.0+git.`). Determines `ARCH="$(dpkg --print-architecture 2>/dev/null || echo amd64)"`. Builds both `dist/zarah_${VERSION}_${ARCH}.deb` (workstation CLI at `/usr/bin/zarah`) and `dist/zarah-server_${VERSION}_${ARCH}.deb` (self-contained systemd daemon with `Conflicts: zarah`, `Replaces: zarah`, `Recommends: git`, hardened `/lib/systemd/system/zarah.service`, and `0600` conffile `/etc/zarah/server.env` defaulting to `ZARAH_LISTEN=127.0.0.1:7842` with leak-free atomic token generation in `postinst`). Sets explicit `chmod 0755` on staging directories in both packages and removes staging trees after `dpkg-deb --root-owner-group --build`.
8. **`.make/install-system.sh`**: Copies `$TARGET_DIR/release/$BINARY_NAME` to `/usr/local/bin/$BINARY_NAME` with `install -D -m 755` (`sudo` only if non-root and parent dir not writable). Fails with `error: missing binary: <SRC>` and `hint:  run make build-linux first` if missing.
9. **`.make/uninstall-system.sh`**: Removes `/usr/local/bin/$BINARY_NAME` (`sudo` only if non-root and parent dir not writable). Prints `Not installed: /usr/local/bin/zarah` and exits `0` when absent.
10. **`.make/deploy.sh`**: Builds/packages (unless `BUILD=0` or `DEB=`) for the remote host's detected architecture and deploys/upgrades `zarah-server_<version>_<arch>.deb` over SSH/SCP to `HOST=<ip-or-host>` using `dpkg -i --force-confdef --force-confold`, with optional atomic `LISTEN=` and `WEB=` overrides for `/etc/zarah/server.env` and `DRY_RUN=1` support.

### Test fixtures layout (`testdata/`)

Shared non-Go test fixtures used by `003`..`013` live under `testdata/` (with `.gitkeep` only when a subdirectory would otherwise be empty). Unit tests use `t.TempDir()` for all mutable state and never write to the working tree.

## Acceptance

- `make help` prints all 14 documented targets sorted alphabetically (`build`, `build-linux`, `clean`, `deploy`, `fmt`, `help`, `install`, `install-system`, `lint`, `package`, `quality`, `test`, `uninstall`, `uninstall-system`).
- `make build` produces executable `target/debug/zarah` and `./target/debug/zarah version` succeeds.
- `make build-linux` produces static executable `target/release/zarah` (verified with `file target/release/zarah` showing `statically linked` or `CGO_ENABLED=0` build success).
- `make quality` runs `go fmt ./...`, `go vet ./...`, and `go test -v ./...`, exiting `0`.
- `make package` produces `dist/zarah_*.deb` and `dpkg-deb -c dist/zarah_*.deb` lists `./usr/bin/zarah`.
- `PREFIX=$(mktemp -d) make install` copies `zarah` into `$PREFIX/bin/zarah`; `PREFIX=... make uninstall` removes it cleanly.
- `make clean` removes `target/` and `dist/`.
- `test -x .make/*.sh` and `bash -n .make/*.sh` succeed with zero errors.

## Out of scope

- Project identity resolution and UUIDv7 (`003`).
- Core memory store and compaction (`004`).
- SQLite FTS5 index (`005`).
- MCP server (`006`), hooks (`007`), and agent plugin installers (`008`).
- Repository bootstrap (`009`) and cross-agent handoff (`010`).
- HTTP/REST sync (`011`, `012`) and Web console (`013`).
- Full README and `docs/` (`014`).

## Tasks

Check a box only in the change that implements that task. One change implements one task and stops. Set this spec to `done` in [INDEX.md](INDEX.md) only when every box is checked. Prefer one git commit per task. Keep each task atomic — do not join independent deliverables with "and".

- [x] 002.1 Create core build, test, and clean scripts — add executable `.make/build.sh`, `.make/build-linux.sh`, `.make/test.sh`, and `.make/clean.sh`; verify `bash -n .make/*.sh` and running `./.make/build.sh` produces `target/debug/zarah`.
- [x] 002.2 Create user-local install and uninstall scripts — add executable `.make/install.sh` and `.make/uninstall.sh` handling `PREFIX`, `SUDO_USER`, and missing-binary hints; verify `bash -n` and round-trip with a temp `PREFIX` after `./.make/build-linux.sh`.
- [x] 002.3 Create Debian packaging scripts — add executable `.make/package.sh`, `.make/install-system.sh`, and `.make/uninstall-system.sh` staging `/usr/bin/zarah` into `dist/zarah_<version>_<arch>.deb`; verify `bash -n` and `dpkg-deb -c dist/zarah_*.deb` lists `./usr/bin/zarah`.
- [x] 002.4 Add root `Makefile` and verify harness — create canonical root `Makefile` with mandatory opening lines, single alphabetical `.PHONY`, `grep+awk` `help`, and `quality: fmt lint test`; verify `make help`, `make build`, `make build-linux`, `make quality`, `make package`, and `make clean` all pass.
