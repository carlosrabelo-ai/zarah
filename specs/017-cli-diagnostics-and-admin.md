# 017 — CLI diagnostics and project administration

- Status: `implementing`
- Depends on: `001, 003, 004, 005, 008, 011, 012, 013, 016`

## Goal

Provide `zarah doctor` to diagnose local configuration, index, spool, plugins, and remote sync server health, and `zarah projects` (`list` and `rm`) to inspect and safely remove local projects while keeping the SQLite FTS5 index consistent.

## Invariants

From [000-constitution.md](000-constitution.md):

- Zero new external dependencies in `go.mod`; use only Go standard library and existing internal packages.
- Bearer tokens and secrets are never printed in `stdout`, `stderr`, JSON reports, or error strings.
- `zarah doctor` is strictly read-only: it never mutates Markdown state, logs, handoffs, spool queues, or configuration files, and bounds HTTP probes with `cfg.Sync.TimeoutMS`.
- `zarah projects list` pins `_global` first, sorts remaining projects by `updated_at` descending, and ignores empty `.lock`-only directories.
- `zarah projects rm` rejects `_global`, validates `projectid.IsValidRepoID`, refuses to delete without explicit `--yes`, and rebuilds the SQLite FTS5 index after removal so stale search hits never remain.

## Behavior

### Data types (`zarah/internal/cli/cmd_doctor.go` & `cmd_projects.go`)

```go
type DoctorCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"` // "ok", "warn", or "fail"
	Detail string `json:"detail"`
}

type DoctorReport struct {
	Version    string        `json:"version"`
	ConfigPath string        `json:"config_path,omitempty"`
	DataDir    string        `json:"data_dir"`
	Checks     []DoctorCheck `json:"checks"`
	OK         bool          `json:"ok"` // true when no check has status "fail"
}

type ProjectEntry struct {
	RepoID           string `json:"repo_id"`
	IsGlobal         bool   `json:"is_global"`
	Revision         uint64 `json:"revision"`
	TokenEstimate    int    `json:"token_estimate"`
	TokenBudget      int    `json:"token_budget"`
	HasActiveHandoff bool   `json:"has_active_handoff"`
	UpdatedAt        string `json:"updated_at,omitempty"`
	RemoteURL        string `json:"remote_url,omitempty"`
}
```

### Diagnostics command (`zarah doctor`)

```text
zarah doctor [--project <dir>] [--json]
```

Checks executed in deterministic order:

1. **`config`**: Reports the effective config path (or `built-in defaults` when missing). Emits `warn` if the config file exists, holds a non-empty `sync.token` or `server.token`, and has permission bits looser than `0600` (`mode & 0o077 != 0`).
2. **`project_id`**: Resolves `--project` (or CWD) via `projectid.Resolve`, reporting `repo_id`, `source`, and `remote_url` (when present). Emits `fail` on invalid `.zarah-id` or resolution error.
3. **`index`**: Opens/probes `index.db` inside `cfg.DataDir` and reports indexed event count. Emits `fail` on unrecoverable open errors.
4. **`spool`**: Calls `spool.NewQueue(cfg.DataDir).Status()` and reports `pending`, `corrupt`, and `rejected` counts. Emits `warn` when `corrupt > 0` or `rejected > 0`.
5. **`plugins`**: Calls `plugins.ListStatus` (or installed-status summary) and reports which agent integrations are installed.
6. **`server_health`** *(only when `cfg.Sync.Enabled && strings.TrimSpace(cfg.Sync.ServerURL) != ""`)*: Sends `GET <server_url>/v1/health` with timeout `cfg.Sync.TimeoutMS`. Reports server version and latency on HTTP `200`; emits `fail` on network error, timeout, or non-`200` status.
7. **`server_auth`** *(only when `cfg.Sync.Enabled && strings.TrimSpace(cfg.Sync.ServerURL) != ""`)*: Sends `GET <server_url>/v1/status` with `Authorization: Bearer <token>` and timeout `cfg.Sync.TimeoutMS`. Reports remote project and event counts on HTTP `200`; emits `fail` on `401` or request error without echoing the token.

Exit codes: `0` when no check has status `"fail"`, `1` when one or more checks fail, `2` on invalid flags or invalid config.

### Project administration command (`zarah projects`)

```text
zarah projects list [--json]
zarah projects rm <repo-id> --yes [--json]
```

- **`list`**:
  - Scans `<data-dir>/projects/` for valid `repo_id` subdirectories.
  - Skips directories that have neither `state.md` nor an active unexpired/unconsumed `handoff.md` (hiding empty `.lock`-only directories).
  - Sorts `_global` first, then remaining entries by `updated_at` descending, then `repo_id` ascending.
  - Prints an aligned text table by default or indented JSON array with `--json`.
- **`rm`**:
  - Requires exactly one positional `<repo-id>` argument; otherwise exits `2`.
  - Rejects `_global` with exact stderr message: `zarah projects rm: cannot remove reserved _global scope` (exit `2`).
  - Rejects IDs failing `projectid.IsValidRepoID` with exact stderr message: `zarah projects rm: invalid repo_id "<id>"` (exit `2`).
  - Rejects missing project directory with stderr message: `zarah projects rm: project "<id>" not found` (exit `1`).
  - Requires `--yes`; without it writes `zarah projects rm: pass --yes to confirm deletion of "<id>"` to stderr and exits `2` without touching disk.
  - With `--yes`: deletes `<data-dir>/projects/<repo-id>`, rebuilds the FTS5 index via `idx.RebuildAll(ctx)` when `index.db` can be opened, and prints summary text or JSON (`{"repo_id":"<id>","removed":true,"reindexed":true}`).

### CLI dispatch (`zarah/internal/cli/cli.go`)

- Add `doctor` and `projects` entries to `printUsage` and dispatch them in `Run`.

## Acceptance

- `zarah/internal/cli/cmd_doctor_test.go`:
  - `TestDoctorLocalChecksAndPermissionsWarn` (verifies `config`, `project_id`, `index`, `spool`, and `plugins` checks; verifies `0644` config with token triggers `warn` while `0600` stays `ok`; verifies non-zero `corrupt`/`rejected` spool triggers `warn`).
  - `TestDoctorRemoteHealthAndAuthChecks` (uses `httptest.Server` covering `200`, `401`, and unreachable server; asserts exit codes `0` vs `1` and asserts the literal Bearer token never appears in `stdout` or `stderr`).
- `zarah/internal/cli/cmd_projects_test.go`:
  - `TestProjectsListOrderingAndSkipsLockOnly` (verifies `_global` pinned first, projects ordered by `updated_at` desc, active handoff badge reported, and empty `.lock`-only directory hidden).
  - `TestProjectsRemoveGuardsAndReindex` (verifies `_global` blocked exit `2`, invalid ID exit `2`, missing `--yes` exit `2`, missing project exit `1`, and confirmed deletion removes directory and clears events from subsequent `zarah search`).
- Human-runnable checkpoint:
  - `make build && ./target/debug/zarah doctor --json` exits `0` or `1` with valid structured JSON containing no secrets.
  - `./target/debug/zarah projects list --json` prints valid JSON array of local projects.
  - `make quality` exits `0`.

## Out of scope

- Remote project deletion endpoint (`DELETE /v1/projects/{repoID}`) on `zarah serve`.
- Continuous integration workflow (`018`).
- Public bilingual documentation updates (`019`).

## Tasks

Check a box only in the change that implements that task. One change implements one task and stops. Set this spec to `done` in [INDEX.md](INDEX.md) only when every box is checked. Prefer one git commit per task. Keep each task atomic — do not join independent deliverables with "and".

- [x] 017.1 Implement local checks for `zarah doctor` — add `zarah/internal/cli/cmd_doctor.go` covering `config`, `project_id`, `index`, `spool`, and `plugins` checks plus `TestDoctorLocalChecksAndPermissionsWarn` in `cmd_doctor_test.go`; verify tests pass.
- [ ] 017.2 Add remote server checks to `zarah doctor` — add bounded `server_health` (`/v1/health`) and `server_auth` (`/v1/status`) probes with strict token redaction in `cmd_doctor.go` plus `TestDoctorRemoteHealthAndAuthChecks` in `cmd_doctor_test.go`; verify tests pass.
- [ ] 017.3 Implement `zarah projects list` — add `zarah/internal/cli/cmd_projects.go` listing valid projects (`_global` first, `.lock`-only skipped, table and `--json`) plus `TestProjectsListOrderingAndSkipsLockOnly` in `cmd_projects_test.go`; verify tests pass.
- [ ] 017.4 Implement `zarah projects rm` — add safe removal with `_global` guard, `--yes` confirmation, and FTS5 `RebuildAll` in `cmd_projects.go` plus `TestProjectsRemoveGuardsAndReindex` in `cmd_projects_test.go`; verify tests pass.
- [ ] 017.5 Wire `doctor` and `projects` into CLI dispatch — register both commands in `zarah/internal/cli/cli.go`, run `zarah doctor --json` and `zarah projects list --json`, and verify `make quality` exits `0`.
