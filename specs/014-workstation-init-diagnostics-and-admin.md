# 014 — Workstation init, diagnostics, and admin

- Status: `done`
- Depends on: `001, 002, 003, 004, 005, 008, 011, 012`

## Goal

Provide guided minimal `0600` workstation configuration generation (`zarah init`), read-only local/remote health diagnostics (`zarah doctor`), and safe local project listing/removal (`zarah projects list|rm`).

## Invariants

From [000-constitution.md](000-constitution.md):

- `zarah init` writes minimal non-default YAML via `atomicfile.Write(destPath, data, 0o600)`, omitting redundant defaults and the `server:` block.
- Existing config files are never overwritten by `zarah init` unless `--force` is passed.
- Bearer tokens are redacted (`[REDACTED]`) in all `init` and `doctor` outputs and error strings.
- `zarah doctor` is strictly read-only across local state and remote probes.
- `zarah projects rm` refuses to remove `_global` and requires `--yes` confirmation.

## Behavior

### Guided initialization (`zarah/internal/cli/cmd_init.go`)

- `zarah init [--server-url <url>] [--token <token> | --token-stdin] [--machine-id <id>] [--force] [--no-verify] [--json]`.
- Validates `--server-url` (`http://` or `https://` with non-empty host, no whitespace), rejects `--token` combined with `--token-stdin`, and requires `--server-url` when a token is provided.
- `--token-stdin`: reads single-line trimmed token capped at `maxInitTokenBytes = 4096`.
- Writes minimal YAML (`machine_id` and/or `sync.{enabled,server_url,token}` or comment stub when empty) with mode `0600`.
- Unless `--no-verify`, probes `GET /v1/health` (and authenticated `GET /v1/status` when token is non-empty) with `initVerifyTimeout = 1500ms`; exits `1` on verification failure while preserving the written file and reporting `verified: false`.

### Read-only diagnostics (`zarah/internal/cli/cmd_doctor.go`)

- `zarah doctor [--project <dir>] [--json]`.
- Runs local checks: `config` (warns when token is set and permissions expose group/other bits), `project_id`, `index` (counts events or warns on rebuild needed), `spool` (warns if `corrupt > 0` or `rejected > 0`), and `plugins` (lists installed tools).
- When `cfg.Sync.Enabled` and `cfg.Sync.ServerURL` is set, appends remote probes: `server_health` (`GET /v1/health`) and `server_auth` (`GET /v1/status` with Bearer token).
- Prints `[OK|WARN|FAIL] <name>: <detail>` (or JSON `DoctorReport`). Exits `0` if no check has status `fail`, `1` otherwise.

### Local project administration (`zarah/internal/cli/cmd_projects.go`)

- `zarah projects list [--json]`: scans `<data-dir>/projects/`, skips invalid names and empty `.lock`-only directories, includes handoff-only projects, sorts `_global` first then `updated_at` descending then `repo_id` ascending, and prints a `tabwriter` table (`PROJECT`, `REV`, `TOKENS`, `HANDOFF`, `UPDATED`) or JSON.
- `zarah projects rm <repo-id> --yes [--json]`: refuses `_global`, validates `repo_id`, requires `--yes`, verifies directory exists, removes `<data-dir>/projects/<repo-id>`, and runs full `RebuildAll` when `index.db` exists.

## Acceptance

- `zarah/internal/cli/cmd_init_test.go`: `TestInitWritesMinimalConfig0600`, `TestInitRefusesOverwriteWithoutForce`, `TestInitTokenStdinAndServerVerification`.
- `zarah/internal/cli/cmd_doctor_test.go`: `TestDoctorLocalChecksAndPermissionsWarn`, `TestDoctorRemoteHealthAndAuthChecks`.
- `zarah/internal/cli/cmd_projects_test.go`: `TestProjectsListOrderingAndSkipsLockOnly`, `TestProjectsRemoveGuardsAndReindex`.
- Checkpoint: run `./target/debug/zarah doctor --json` and `./target/debug/zarah projects list --json` in an isolated temp `XDG_CONFIG_HOME`/`XDG_DATA_HOME`.

## Out of scope

- Full bilingual documentation of these commands (`015`).

## Tasks

- [x] 014.1 Implement `zarah init` command — add `zarah/internal/cli/cmd_init.go` and `cmd_init_test.go` with minimal `0600` YAML generation, `--token-stdin`, `--force`, and server verification.
- [x] 014.2 Implement `zarah doctor` command — add `zarah/internal/cli/cmd_doctor.go` and `cmd_doctor_test.go` covering local/remote read-only diagnostics and token redaction.
- [x] 014.3 Implement `zarah projects` command — add `zarah/internal/cli/cmd_projects.go` and `cmd_projects_test.go` covering `list` ordering and guarded `rm --yes` with full reindex.
