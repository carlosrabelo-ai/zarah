# 021 — Guided workstation initialization

- Status: `implementing`
- Depends on: `001, 011, 012, 017`

## Goal

Provide `zarah init` to generate a minimal, permission-hardened (`0600`) workstation `config.yaml` containing only non-default overrides and optionally verify connectivity and authentication against the configured sync server.

## Invariants

From [000-constitution.md](000-constitution.md):

- Zero new external dependencies in `go.mod`; write files using `atomicfile.Write(path, data, 0o600)`.
- Generated `config.yaml` never includes redundant built-in defaults or the `server:` block.
- Bearer tokens are never echoed in `stdout`, `stderr`, JSON output, or error strings.
- Existing config files are never overwritten unless `--force` is explicitly provided.

## Behavior

### CLI command (`zarah/internal/cli/cmd_init.go`)

```text
zarah init [--server-url <url>] [--token <token> | --token-stdin] [--machine-id <id>] [--force] [--no-verify] [--json]
```

- Destination path resolution: honors global `--config`, then `$ZARAH_CONFIG`, else `config.DefaultConfigPath()`.
- Input validation (exit `2`):
  - Reject combining `--token` and `--token-stdin`.
  - Require `--server-url` when `--token` or `--token-stdin` is supplied.
  - Validate `--server-url` (when non-empty) has scheme `http` or `https` and a non-empty host.
  - Normalize `--machine-id` (when non-empty) via `config.SanitizeMachineID`.
  - When `--token-stdin` is set, read trimmed single token from stdin (max 4,096 bytes); reject empty input.
  - If destination file already exists and `--force` is false, exit `2` with exact stderr message:
    `zarah init: config already exists at <path> (pass --force to overwrite)`
- Minimal YAML output:
  - Emit `machine_id: <sanitized>` only when `--machine-id` was provided.
  - Emit `sync:` section (`enabled: true`, `server_url: <url>`, and quoted `token: "<token>"` when supplied) only when `--server-url` was provided.
  - Write atomically via `atomicfile.Write(destPath, data, 0o600)` (creating parent directories as needed).
- Optional server verification (when `--server-url != ""` and `!noVerify`):
  - Probe `GET <server_url>/v1/health` with `1500ms` timeout.
  - When a token was provided, also probe `GET <server_url>/v1/status` with `Authorization: Bearer <token>` and `1500ms` timeout.
  - Report result in human-readable summary or JSON (`{"path":"...","mode":"0600","sync_enabled":bool,"verified":bool,"verify_error":"..."}`) without ever printing the token.
  - Keep the written file even if verification fails; return exit `1` when verification fails, or `0` when verification passes or `--no-verify` was set.
- Register `init` in `zarah/internal/cli/cli.go` (`printUsage` and `Run`).

## Acceptance

- `zarah/internal/cli/cmd_init_test.go`:
  - `TestInitWritesMinimalConfig0600` (asserts output contains only `sync:` and optional `machine_id`, no `server:` block, no redundant defaults, mode `0600`, and loads cleanly via `config.Load`).
  - `TestInitRefusesOverwriteWithoutForce` (asserts exit `2` with exact message when file exists without `--force`, and succeeds with `--force`).
  - `TestInitTokenStdinAndServerVerification` (exercises `--token-stdin`, `httptest.Server` returning `200` and `401`, `--no-verify`, and asserts the literal token never appears in `stdout` or `stderr`).
- Human-runnable checkpoint:
  - `TMP=$(mktemp -d) && make build && ./target/debug/zarah --config "$TMP/config.yaml" init --server-url http://127.0.0.1:7842 --no-verify --json` writes a minimal `0600` config file and exits `0`.
  - `make quality` exits `0`.

## Out of scope

- Interactive TUI wizards or third-party prompt libraries.
- Generating `/etc/zarah/server.env` for server daemons.
- Public bilingual documentation updates (`022`).

## Tasks

Check a box only in the change that implements that task. One change implements one task and stops. Set this spec to `done` in [INDEX.md](INDEX.md) only when every box is checked. Prefer one git commit per task. Keep each task atomic — do not join independent deliverables with "and".

- [x] 021.1 Implement minimal config generation and overwrite guard — add `zarah/internal/cli/cmd_init.go` handling `--server-url`, `--token`, `--token-stdin`, `--machine-id`, `--force`, and atomic `0600` write plus `TestInitWritesMinimalConfig0600` and `TestInitRefusesOverwriteWithoutForce` in `cmd_init_test.go`; verify tests pass.
- [x] 021.2 Add optional server verification to `zarah init` — probe `/v1/health` and `/v1/status` with `1500ms` timeout, `--no-verify`, and token redaction plus `TestInitTokenStdinAndServerVerification` in `cmd_init_test.go`; verify tests pass.
- [ ] 021.3 Wire `init` into CLI dispatch — register `init` in `zarah/internal/cli/cli.go`, run the temp-dir checkpoint, and verify `make quality` exits `0`.
