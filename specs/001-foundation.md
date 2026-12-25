# 001 — Foundation

- Status: `done`
- Depends on: `000`

## Goal

Establish the Go module, canonical bootstrap files, atomic file writer, strict YAML configuration loader, and a buildable `zarah` binary that prints version and usage information with isolated CLI tests.

## Invariants

From [000-constitution.md](000-constitution.md):

- Module root is the repository root (`go.mod` at root); all `.go` files live inside `zarah/`.
- `zarah/cmd/zarah/main.go` is strictly ≤ 50 lines and contains only version metadata, `cli.Run` delegation, and `os.Exit`.
- External dependencies in this spec are limited to `gopkg.in/yaml.v3` (`v3.0.1`) plus the Go standard library.
- Leaf package `zarah/internal/atomicfile` uses only the Go standard library.
- No generic filenames (`utils.go`, `helpers.go`, `common.go`).
- Root `LICENSE`, `README.md` stub, `README-PT.md` stub, `.skeleton.yaml`, and canonical `.gitignore` are created as the earliest foundation files.
- `.gitignore` must leave `zarah/` tracked using `/zarah` plus `!/zarah/` (never bare `zarah`), ignore `/target/` and `/dist/`, and contain no AI/agent tooling ignores.
- Errors returned from `internal/atomicfile` and `internal/config` are wrapped with `%w` and never panic.

## Behavior

### Repository bootstrap files

- `go.mod`: `module github.com/carlosrabelo/zarah`, `go 1.24`, requiring `gopkg.in/yaml.v3 v3.0.1`.
- `.skeleton.yaml`: `install: true`, `package: true`, `install_system: true`, `windows: false`.
- `LICENSE`: MIT License.
- `README.md` and `README-PT.md`: minimal bilingual bootstrap stubs with matching heading hierarchy (`# zarah`, `## Installation` / `## Instalação`, `## Development` / `## Desenvolvimento`, `## License` / `## Licença`) referencing `LICENSE`. Full README depth and `docs/` wait for `015`.
- `.gitignore`: 76-character `====` banners in exact order `SECRETS` (`.env`, `.env.*`, `!.env.example`, `*.key`, `*.pem`, `credentials.json`), `GO` (`/target/`, `/dist/`, `/zarah`, `!/zarah/`, `coverage.out`, `coverage.html`), `EDITORS` (`.vscode/`, `.idea/`, `*.swp`, `*.swo`, `*~`), `OS` (`.DS_Store`, `Thumbs.db`).

### Atomic file I/O (`zarah/internal/atomicfile`)

- `SyncDir(dir string) error`: opens `dir` and calls `Sync()` so prior renames inside `dir` are durable.
- `Write(path string, data []byte, perm os.FileMode) error`: creates parent directories (`0o755`), writes to a temp file (`.zarah-*.tmp`) in the target directory, applies `Chmod(perm)`, calls `Sync()` and `Close()`, atomically renames to `path`, and calls `SyncDir(dir)`. Cleans up the temp file on failure.
- `WritePreservingMode(path string, data []byte, defaultPerm os.FileMode) error`: stats `path`; if it exists uses its `Mode().Perm()`, otherwise uses `defaultPerm`, then delegates to `Write`.

### Configuration loader (`zarah/internal/config`)

- Structs `Config`, `SyncConfig`, and `ServerConfig` with YAML tags matching `data_dir`, `machine_id`, `token_budget`, `global_token_budget`, `include_global`, `dedup_threshold`, `wip_ttl_days`, `dead_end_ttl_days`, `sync.{enabled,server_url,token,timeout_ms}`, and `server.{listen,token,auto_commit,commit_interval_sec,web_enabled}`.
- `Default() Config`: `DataDir` resolves to `$XDG_DATA_HOME/zarah` (or `~/.local/share/zarah`); `MachineID` is `SanitizeMachineID(os.Hostname())`; `TokenBudget: 1500`; `GlobalTokenBudget: 500`; `IncludeGlobal: true`; `DedupThreshold: 0.85`; `WIPTTLDays: 14`; `DeadEndTTLDays: 90`; `Sync: {Enabled: false, TimeoutMS: 1500}`; `Server: {Listen: "127.0.0.1:7842", AutoCommit: true, CommitIntervalSec: 30, WebEnabled: false}`.
- `DefaultConfigPath() (string, error)`: `$XDG_CONFIG_HOME/zarah/config.yaml` (or `~/.config/zarah/config.yaml`).
- `SanitizeMachineID(raw string) string`: lowercases, trims, collapses non-`[a-z0-9]` runs to single `-`, strips edge `-`, caps at 64 chars, defaults empty output to `"local"`.
- `ExpandHomePath(raw string) (string, error)`: expands exact `"~"` or `"~/"` prefix using `os.UserHomeDir()`.
- `Load(explicitPath string) (Config, error)`:
  - Precedence: built-in defaults < YAML file < `ZARAH_*` env overrides.
  - Missing config file is ignored for the default path, but fails when passed explicitly via `explicitPath` or `ZARAH_CONFIG` with `config file not found: <path>`.
  - Uses `yaml.NewDecoder` with `dec.KnownFields(true)` so unknown YAML keys fail validation; empty files (`io.EOF`) succeed with defaults.
  - Env overrides: `ZARAH_DATA_DIR`, `ZARAH_MACHINE_ID` (sanitized), `ZARAH_TOKEN_BUDGET`, `ZARAH_GLOBAL_TOKEN_BUDGET`, `ZARAH_SERVER_URL`, `ZARAH_SERVER_TOKEN` (sets both `Sync.Token` and `Server.Token`), `ZARAH_SYNC_ENABLED`, `ZARAH_SYNC_TOKEN` (overrides `Sync.Token`).
  - Expands `~` in `DataDir` and validates bounds: non-empty `DataDir`, `TokenBudget` in `[100, 32000]`, `GlobalTokenBudget` in `[100, 8000]`, `DedupThreshold` in `(0, 1]` (rejecting `NaN`), `WIPTTLDays >= 1`, `DeadEndTTLDays >= 1`, `Sync.TimeoutMS` in `[100, 60000]`, `Server.CommitIntervalSec` in `[1, 3600]`.

### Entry point and CLI dispatch (`zarah/cmd/zarah`, `zarah/internal/cli`)

- `zarah/cmd/zarah/main.go` (13 lines): holds `var version = "dev"` and calls `os.Exit(cli.Run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr, version))`.
- `cli.Run(args []string, stdin io.Reader, stdout, stderr io.Writer, version string) int` parses global flags (`--config`, `--data-dir`, `--version`, `-h`/`--help`), prints usage when no command is given or on `help`, prints `zarah <version>\n` on `version`/`--version`, and returns exit code `2` with `zarah: unknown command %q\n` for unknown subcommands.
- `zarah/internal/cli/cli_test.go` defines `TestMain` isolating tests from host config files, `XDG_CONFIG_HOME`, `XDG_DATA_HOME`, `ZARAH_*` env vars, and setting `ZARAH_NO_SSH_CONFIG=1`.

## Acceptance

- `git check-ignore -v zarah/cmd/zarah/main.go` prints nothing.
- `zarah/internal/atomicfile/atomicfile_test.go`: `TestWriteAtomic`, `TestWritePreservingMode`, `TestSyncDir`.
- `zarah/internal/config/config_test.go`: `TestDefaultConfig`, `TestLoadPrecedence`, `TestEnvOverrides`, `TestUnknownYAMLFieldRejected`, `TestValidateBoundaries`, `TestExpandHomePath`, `TestValidateRejectsNaNAndEmptyDataDir`.
- `zarah/internal/cli/cli_test.go`: `TestCLITestsIsolatedFromHostConfig`, `TestVersionCommand`, `TestHelpCommand`, `TestUnknownCommandExitCode2`, `TestGlobalFlagsAndLoadConfig`.
- `zarah/cmd/zarah/main_test.go`: `TestBinaryVersionAndHelp`.
- Checkpoint: `go build -o target/debug/zarah ./zarah/cmd/zarah && ./target/debug/zarah version && ./target/debug/zarah --help`.

## Out of scope

- Root `Makefile`, `.make/*.sh` automation, `.deb` packaging, and CI workflow (`002`).
- Project identity and UUIDv7 generation (`003`).
- Subcommands beyond `help` and `version` (`003`–`014`).
- Full bilingual README depth and `docs/` guides (`015`).

## Tasks

- [x] 001.1 Bootstrap module and repository files — create `go.mod`, `.skeleton.yaml`, `LICENSE`, `README.md` stub, `README-PT.md` stub, and canonical `.gitignore` keeping `zarah/` tracked.
- [x] 001.2 Implement atomic file writer — add `zarah/internal/atomicfile/atomicfile.go` and `atomicfile_test.go` (`Write`, `WritePreservingMode`, `SyncDir`).
- [x] 001.3 Implement YAML config loader — add `zarah/internal/config/config.go` and `config_test.go` with strict `KnownFields(true)` decoding, defaults, `ZARAH_*` overrides, and boundary validation.
- [x] 001.4 Implement CLI entry point and base dispatcher — add `zarah/cmd/zarah/main.go`, `main_test.go`, `zarah/internal/cli/cli.go`, and isolated `cli_test.go` (`TestMain`) supporting `version`, `help`, and global flags.
