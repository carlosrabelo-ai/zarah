# 018 — Continuous integration workflow and coverage gate

- Status: `implementing`
- Depends on: `002, 015`

## Goal

Enforce automated formatting, `make quality`, race detection, ≥ 80% core package coverage, static Linux release builds, and Debian package verification on every push and pull request through GitHub Actions.

## Invariants

From [000-constitution.md](000-constitution.md):

- Workflow uses least-privilege permissions (`permissions: contents: read`) and requires zero repository secrets.
- Test runs isolate `XDG_CONFIG_HOME`, `XDG_DATA_HOME`, and set `ZARAH_NO_SSH_CONFIG=1` so CI and local runs never leak into host configs.
- Automation helper scripts live under `.make/` with no extra `Makefile` target aliases.
- Core deterministic packages (`uuidv7`, `projectid`, `memory`, `index`, `spool`) must maintain ≥ 80.0% statement coverage.

## Behavior

### Core coverage script (`.make/check-coverage.sh`)

- Executable bash script (`0755`) starting with `set -euo pipefail`.
- Creates an isolated temporary directory via `mktemp -d` with `trap 'rm -rf "$TMP_DIR"' EXIT`, exports `XDG_CONFIG_HOME="$TMP_DIR/config"`, `XDG_DATA_HOME="$TMP_DIR/data"`, and `ZARAH_NO_SSH_CONFIG=1`, and unsets `ZARAH_*` sync/server overrides.
- Checks the five core packages:
  - `./zarah/internal/uuidv7`
  - `./zarah/internal/projectid`
  - `./zarah/internal/memory`
  - `./zarah/internal/index`
  - `./zarah/internal/spool`
- For each package, runs `go test -coverprofile="$TMP_DIR/cover.out" "$pkg"`, extracts the total statement coverage percentage via `go tool cover -func="$TMP_DIR/cover.out"`, prints `<pkg>: <pct>%`, and fails with exit code `1` if any package is below `80.0%`.

### GitHub Actions workflow (`.github/workflows/ci.yml`)

- Triggers on `push` (`branches: [master, main]`, `tags: ["v*"]`) and `pull_request`.
- Top-level `permissions: contents: read`.
- Single job `verify` running on `ubuntu-latest`:
  1. `actions/checkout@v4`
  2. `actions/setup-go@v5` with `go-version-file: go.mod`
  3. **Check formatting**: `test -z "$(gofmt -l zarah/)"`
  4. **Quality gate**: `make quality`
  5. **Race detector**: runs `go test -race ./...` with isolated `XDG_CONFIG_HOME`, `XDG_DATA_HOME`, and `ZARAH_NO_SSH_CONFIG=1`
  6. **Core coverage gate (>= 80%)**: `./.make/check-coverage.sh`
  7. **Build release binary and Debian packages**: `make build-linux && make package`
  8. **Verify Debian packages**: confirms `dist/zarah_*_amd64.deb` and `dist/zarah-server_*_amd64.deb` exist and runs `dpkg-deb --info` on each.

## Acceptance

- Human-runnable checkpoints:
  - `./.make/check-coverage.sh` prints statement coverage ≥ 80.0% for all five core packages and exits `0`.
  - `make quality` exits `0`.
  - `go test -race ./...` exits `0`.
  - `make build-linux && make package` succeeds and produces both `.deb` artifacts inspected cleanly by `dpkg-deb --info`.
  - `.github/workflows/ci.yml` parses as valid YAML containing `permissions: contents: read` and all six verification steps.

## Out of scope

- Automated GitHub Release publishing or artifact signing.
- Automated SSH deployment jobs from CI.
- Public bilingual documentation updates (`019`).

## Tasks

Check a box only in the change that implements that task. One change implements one task and stops. Set this spec to `done` in [INDEX.md](INDEX.md) only when every box is checked. Prefer one git commit per task. Keep each task atomic — do not join independent deliverables with "and".

- [x] 018.1 Add core coverage gate script — create executable `.make/check-coverage.sh` enforcing ≥ 80.0% coverage across `uuidv7`, `projectid`, `memory`, `index`, and `spool`; verify `./.make/check-coverage.sh` exits `0`.
- [ ] 018.2 Add GitHub Actions CI workflow — create `.github/workflows/ci.yml` running formatting, `make quality`, `-race`, `.make/check-coverage.sh`, `make build-linux`, `make package`, and `dpkg-deb --info`; verify YAML validity and local command equivalents pass.
