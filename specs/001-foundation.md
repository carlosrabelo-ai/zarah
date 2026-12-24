# 001 — Foundation

- Status: `implementing`
- Depends on: `000`

## Goal

Establish the Go module, canonical repository bootstrap files, YAML configuration loader, and a buildable `zarah` binary that prints version and usage information.

## Invariants

From [000-constitution.md](000-constitution.md):

- Module root is the repository root (`go.mod` at root); all `.go` files live inside `zarah/`.
- `zarah/cmd/zarah/main.go` is strictly ≤ 50 lines and contains only version metadata, wiring, and exit-code propagation.
- External dependencies in this spec are limited to `gopkg.in/yaml.v3` plus the Go standard library.
- No generic filenames (`utils.go`, `helpers.go`, `common.go`).
- Root `LICENSE`, `README.md` stub, `README-PT.md` stub, and canonical `.gitignore` are created as the earliest foundation commits.
- `.gitignore` must leave `zarah/` tracked: use `/zarah` plus `!/zarah/` (never bare `zarah`), ignore `target/` and `dist/`, and contain no AI/agent tooling ignores.
- Errors returned from `internal/config` are wrapped with `%w` and never panic.

## Behavior

### Bootstrap files (repository root)

1. **`LICENSE`**: Standard MIT License text.
2. **`README.md` (bootstrap stub)**: Contains only:
   - `# zarah` and a single-line present-tense description: `Persistent file-first Markdown memory system for coding agents with zero-LLM deterministic compaction and HTTP/REST sync.`
   - Minimal `## Installation` block showing `make build-linux` and `make install`.
   - Minimal `## Development` block showing `make build`, `make test`, and `make quality`.
   - `## License` linking to `[LICENSE](LICENSE)`.
3. **`README-PT.md` (bootstrap stub)**: Brazilian Portuguese mirror with identical headings (`# zarah`, `## Instalação`, `## Desenvolvimento`, `## Licença`) matching `diff <(grep "^[#]" README.md) <(grep "^[#]" README-PT.md)` with empty output.
4. **`.gitignore`**: Exact 76-character `====` banners in priority order:

```gitignore
# ============================================================================
# SECRETS
# ============================================================================

# Directories
# (none - secrets are typically files)

# Files
.env
.env.*
!.env.example
*.key
*.pem
credentials.json

# ============================================================================
# GO
# ============================================================================

# Directories
target/
dist/

# Files
/zarah
!/zarah/
coverage.out
coverage.html

# ============================================================================
# EDITORS
# ============================================================================

# Directories
.vscode/
.idea/

# Files
*.swp
*.swo
*~

# ============================================================================
# OS
# ============================================================================

# Files
.DS_Store
Thumbs.db
```

### Go module (`go.mod`)

```go
module github.com/carlosrabelo/zarah

go 1.24

require gopkg.in/yaml.v3 v3.0.1
```

### Configuration (`zarah/internal/config/config.go`)

```go
package config

type Config struct {
	DataDir        string       `yaml:"data_dir"`
	MachineID      string       `yaml:"machine_id"`
	TokenBudget       int          `yaml:"token_budget"`
	GlobalTokenBudget int          `yaml:"global_token_budget"`
	IncludeGlobal     bool         `yaml:"include_global"`
	DedupThreshold    float64      `yaml:"dedup_threshold"`
	WIPTTLDays     int          `yaml:"wip_ttl_days"`
	DeadEndTTLDays int          `yaml:"dead_end_ttl_days"`
	Sync           SyncConfig   `yaml:"sync"`
	Server         ServerConfig `yaml:"server"`
}

type SyncConfig struct {
	Enabled   bool   `yaml:"enabled"`
	ServerURL string `yaml:"server_url"`
	Token     string `yaml:"token"`
	TimeoutMS int    `yaml:"timeout_ms"`
}

type ServerConfig struct {
	Listen            string `yaml:"listen"`
	Token             string `yaml:"token"`
	AutoCommit        bool   `yaml:"auto_commit"`
	CommitIntervalSec int    `yaml:"commit_interval_sec"`
	WebEnabled        bool   `yaml:"web_enabled"`
}

func Default() Config
func DefaultConfigPath() (string, error)
func Load(explicitPath string) (Config, error)
func (c Config) Validate() error
```

#### Defaults

- `DataDir`: `$XDG_DATA_HOME/zarah` if set, else `~/.local/share/zarah`.
- `MachineID`: sanitized `os.Hostname()` (lowercased, non-`[a-z0-9-]` replaced with `-`, trimmed, max 64 chars; fallback `"local"`).
- `TokenBudget`: `1500`.
- `GlobalTokenBudget`: `500`.
- `IncludeGlobal`: `true`.
- `DedupThreshold`: `0.85`.
- `WIPTTLDays`: `14`.
- `DeadEndTTLDays`: `90`.
- `Sync.Enabled`: `false`, `Sync.TimeoutMS`: `1500`.
- `Server.Listen`: `"127.0.0.1:7842"`, `Server.AutoCommit`: `true`, `Server.CommitIntervalSec`: `30`, `Server.WebEnabled`: `false`.

#### Config file discovery precedence

1. `explicitPath` (from `--config` flag) — if non-empty and missing, return error `config file not found: <path>`.
2. `$ZARAH_CONFIG` environment variable — if non-empty and missing, return error `config file not found: <path>`.
3. `$XDG_CONFIG_HOME/zarah/config.yaml` (if `XDG_CONFIG_HOME` is set), else `~/.config/zarah/config.yaml` — if missing, silently use `Default()`.

#### Environment variable overrides (applied after YAML decode)

| Env var | Target field | Parsing |
| --- | --- | --- |
| `ZARAH_DATA_DIR` | `Config.DataDir` | Non-empty string |
| `ZARAH_MACHINE_ID` | `Config.MachineID` | Non-empty string, sanitized |
| `ZARAH_TOKEN_BUDGET` | `Config.TokenBudget` | Base-10 integer; error on invalid integer |
| `ZARAH_GLOBAL_TOKEN_BUDGET` | `Config.GlobalTokenBudget` | Base-10 integer; error on invalid integer |
| `ZARAH_SERVER_URL` | `Config.Sync.ServerURL` | Non-empty string |
| `ZARAH_SERVER_TOKEN` | `Config.Sync.Token` and `Config.Server.Token` | Non-empty string |
| `ZARAH_SYNC_ENABLED` | `Config.Sync.Enabled` | Boolean (`true`/`false`); error on invalid boolean |
| `ZARAH_SYNC_TOKEN` | `Config.Sync.Token` | Non-empty string (client-only; overrides `ZARAH_SERVER_TOKEN` for sync client) |

#### Validation rules (`Validate() error`)

- `TokenBudget < 100 || TokenBudget > 32000` → `invalid token_budget <N>: must be between 100 and 32000`.
- `GlobalTokenBudget < 100 || GlobalTokenBudget > 8000` → `invalid global_token_budget <N>: must be between 100 and 8000`.
- `DedupThreshold <= 0 || DedupThreshold > 1` → `invalid dedup_threshold <V>: must be in (0, 1]`.
- `WIPTTLDays < 1` → `invalid wip_ttl_days <N>: must be >= 1`.
- `DeadEndTTLDays < 1` → `invalid dead_end_ttl_days <N>: must be >= 1`.
- `Sync.TimeoutMS < 100 || Sync.TimeoutMS > 60000` → `invalid sync.timeout_ms <N>: must be between 100 and 60000`.
- `Server.CommitIntervalSec < 1 || Server.CommitIntervalSec > 3600` → `invalid server.commit_interval_sec <N>: must be between 1 and 3600`.
- Unknown YAML keys are rejected via `yaml.NewDecoder(...).KnownFields(true)` with error wrapped as `parse config <path>: %w`.

### CLI dispatcher (`zarah/internal/cli/cli.go`)

```go
package cli

func Run(args []string, stdin io.Reader, stdout, stderr io.Writer, version string) int
```

- Handles global flags before subcommand: `--config <path>` (optional), `--data-dir <path>` (optional override).
- Dispatches:
  - No arguments, `help`, `--help`, `-h` → prints concise usage listing planned subcommands to `stdout`, returns `0`.
  - `version`, `--version` → prints `zarah <version>\n` to `stdout`, returns `0`.
  - Any unknown command `<cmd>` → prints `zarah: unknown command "<cmd>"\n` to `stderr`, returns `2`.

### Entry point (`zarah/cmd/zarah/main.go`)

- Declares `var version = "dev"`.
- Calls `os.Exit(cli.Run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr, version))`.
- Must remain ≤ 50 lines.

## Acceptance

- `zarah/internal/config/config_test.go`: `TestDefaultConfig`, `TestLoadPrecedence`, `TestEnvOverrides`, `TestUnknownYAMLFieldRejected`, `TestValidateBoundaries` (table-driven).
- `zarah/internal/cli/cli_test.go`: `TestVersionCommand`, `TestHelpCommand`, `TestUnknownCommandExitCode2`.
- `zarah/cmd/zarah/main_test.go`: `TestBinaryVersionAndHelp` building and executing the binary against a temporary directory.
- Human-runnable checkpoints:
  - `go build -o target/debug/zarah ./zarah/cmd/zarah && ./target/debug/zarah version` prints `zarah dev`.
  - `./target/debug/zarah nonexistent` exits with code `2` and prints `zarah: unknown command "nonexistent"` on stderr.
  - `git check-ignore -v zarah/cmd/zarah/main.go` prints nothing.
  - `diff <(grep "^[#]" README.md) <(grep "^[#]" README-PT.md)` prints nothing.
  - `wc -l zarah/cmd/zarah/main.go` reports ≤ 50.

## Out of scope

- Root `Makefile`, `.make/*.sh` automation scripts, and `.deb` packaging (`002`).
- Path-agnostic project ID resolution and UUIDv7 generation (`003`).
- Markdown storage, deduplication, and compaction (`004`).
- SQLite FTS5 indexing and search (`005`).
- MCP stdio server (`006`) and lifecycle hooks (`007`).
- Agent plugin bundles and tool installers (`008`).
- Zero-LLM repository bootstrap (`009`).
- Cross-agent session handoff (`010`).
- Offline spool and remote HTTP/REST client/server sync (`011`, `012`).
- Embedded read-only Web console (`013`).
- Full bilingual README content and `docs/` guides (`014`).

## Tasks

Check a box only in the change that implements that task. One change implements one task and stops. Set this spec to `done` in [INDEX.md](INDEX.md) only when every box is checked. Prefer one git commit per task. Keep each task atomic — do not join independent deliverables with "and".

- [x] 001.1 Create bootstrap license and README stubs — add root `LICENSE` (MIT), `README.md` stub, and matching `README-PT.md` stub; verify `diff <(grep "^[#]" README.md) <(grep "^[#]" README-PT.md)` is empty.
- [x] 001.2 Create canonical `.gitignore` — add bannered `SECRETS`, `GO` (`target/`, `dist/`, `/zarah`, `!/zarah/`), `EDITORS`, and `OS` sections with zero AI ignores; verify `git check-ignore -v zarah/cmd/zarah/main.go` prints nothing.
- [x] 001.3 Initialize Go module and config package — create `go.mod` (`module github.com/carlosrabelo/zarah`, `go 1.24`, `gopkg.in/yaml.v3`), `zarah/internal/config/config.go`, and `zarah/internal/config/config_test.go`; verify `go test -v ./zarah/internal/config/...` passes.
- [ ] 001.4 Implement CLI dispatcher — add `zarah/internal/cli/cli.go` and `zarah/internal/cli/cli_test.go` covering `help`, `version`, global `--config`/`--data-dir`, and exit code `2` for unknown commands; verify `go test -v ./zarah/internal/cli/...` passes.
- [ ] 001.5 Wire `zarah` entry point — add `zarah/cmd/zarah/main.go` (≤ 50 lines) and `zarah/cmd/zarah/main_test.go`; verify `go build -o target/debug/zarah ./zarah/cmd/zarah && ./target/debug/zarah version` prints `zarah dev`.
