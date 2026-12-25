# zarah

Persistent file-first Markdown memory system for coding agents with zero-LLM deterministic compaction, local SQLite FTS5 search, and VPN-agnostic HTTP/REST sync.

## Highlights

- Store authoritative project memory as plain Markdown files versioned with Git
- Keep every capture, dedup, compaction, and search pipeline 100% deterministic and zero-LLM
- Share project context across workstations using path-agnostic Git remote identity with OpenSSH host alias normalization
- Maintain a compact cross-project developer profile under `_global` with a 500-token ceiling
- Seed existing repositories automatically with `zarah bootstrap` without modifying repo files
- Hand off active task context across agents using consume-once `handoff.md` snapshots
- Search logs and active state locally via SQLite FTS5 BM25 with recency decay, filters, expiration, and retraction history
- Install non-destructive plugins for Antigravity, Claude Code, Gemini CLI, Codex CLI, Cursor, and Command Code
- Sync offline UUIDv7 event spools over localhost or any VPN using Bearer-authenticated HTTP/REST
- Inspect projects, logs, handoffs, search results, and event timelines in an embedded read-only Web console under `/zarah/`

## Overview

zarah gives coding agents durable, token-bounded memory across sessions without relying on external LLM APIs or cloud services. All authoritative data lives on disk as Markdown under `projects/<repo-id>/` (`state.md`, `handoff.md`, and append-only `log/YYYY-MM-DD.md`), while SQLite FTS5 (`index.db`) acts strictly as a disposable derived index.

A strict privacy boundary ensures raw transcripts, prompt histories, tool outputs, and secrets never leave the local machine. Optional multi-machine synchronization works over `localhost`, WireGuard, Tailscale, OpenVPN, ZeroTier, SSH tunnels, or a TLS reverse proxy using a single static Linux binary (`CGO_ENABLED=0`). See [User Guide](docs/user-guide.md), [Architecture Guide](docs/architecture.md), and [MCP, Hooks, and Plugins Guide](docs/mcp-and-hooks.md) for daily workflows, setup, and technical details.

## Prerequisites

- **Go 1.24+** — required to build from source; [download](https://go.dev/dl/)
- **dpkg** — optional, required only for Debian `.deb` packaging and system-wide install
- **VPN or reverse proxy** — optional, recommended when exposing `zarah serve` beyond `127.0.0.1`

## Installation

### Build from Source

```bash
git clone https://github.com/carlosrabelo-ai/zarah.git
cd zarah
make build-linux
```

Install the release binary to `~/.local/bin` (or set `PREFIX` for a custom prefix), or copy it to `/usr/local/bin` with `make install-system` (`sudo` only if needed):

```bash
make install
make uninstall
make install-system
make uninstall-system
```

### Debian Package

`make package` builds both `dist/zarah_<version>_<arch>.deb` (workstation CLI) and `dist/zarah-server_<version>_<arch>.deb` (self-contained systemd sync daemon). Installation and removal of `.deb` packages are manual via `dpkg`:

```bash
make package
sudo dpkg -i dist/zarah_*.deb
sudo dpkg -r zarah
```

To install the server daemon on a dedicated host, configure `/etc/zarah/server.env` (safe default `ZARAH_LISTEN=127.0.0.1:7842` with an auto-generated bearer token), and verify the service:

```bash
sudo dpkg -i dist/zarah-server_*.deb
systemctl status zarah
```

## Quick Start

```bash
make build-linux
make install
zarah plugin install antigravity
zarah bootstrap --project .
zarah state --project .
```

## Usage

### Resolve project identity and seed memory

SSH host aliases configured in `~/.ssh/config` are normalized automatically via `ssh -G` so clones using aliases resolve to the same `repo_id` (set `ZARAH_NO_SSH_CONFIG=1` to disable).

```bash
zarah id --project .
zarah bootstrap --project . --dry-run --json
zarah bootstrap --project . --commits 10
```

### Append, inspect, and search memory

```bash
zarah append --type DECISION --tag sqlite "Use modernc.org/sqlite for static builds"
zarah append --type DECISION --expires 7d "Temporary migration flag"
zarah append --global --type DECISION --tag style "Prefer concise idiomatic Go"
zarah forget <event-id> --reason "Superseded"
zarah history <event-id> --json
zarah state --project .
zarah state --global
zarah search "sqlite" --type DECISION --tag sqlite --since 2026-01-01 --limit 10
zarah search "sqlite" --raw --limit 10
zarah reindex
```

### Cross-agent handoffs

```bash
zarah handoff write --agent claude-code --summary "Refactoring auth cookies" --next "Run auth tests"
zarah handoff show --json
zarah handoff clear
```

### MCP server, lifecycle hooks, and agent plugins

```bash
zarah mcp --project .
zarah hook session-start --project . --format text < /dev/null
zarah hook session-end --project . --format json < /dev/null
zarah plugin list
zarah plugin install all
zarah plugin export --tool claude --out ./zarah-claude-bundle
zarah plugin uninstall cursor
```

### Offline spool and multi-machine sync

```bash
zarah spool status --json
zarah sync --project . --json
zarah sync --global --json
zarah sync --project . --push-only
zarah sync --project . --pull-only
```

### Workstation setup, diagnostics, and project administration

```bash
zarah init --server-url http://10.8.0.1:7842 --token-stdin
zarah doctor --project .
zarah projects list
zarah projects rm <repo-id> --yes
```

### Sync server and optional read-only Web console

```bash
export ZARAH_SERVER_TOKEN="replace-with-at-least-32-random-bytes"
zarah serve --listen 127.0.0.1:7842 --data-dir ~/.local/share/zarah-server
zarah serve --listen 10.8.0.1:7842 --web --commit-interval 30
zarah ui
zarah ui --project .
zarah ui --print
```

## Configuration

`~/.config/zarah/config.yaml` (or `--config <path>` / `ZARAH_CONFIG`) is optional. Omitted keys inherit built-in defaults, so you only need to declare values that differ from them. Use `zarah init` to generate a minimal `0600` workstation configuration with optional server verification.

Minimal workstation config with sync enabled:

```yaml
sync:
  enabled: true
  server_url: http://10.8.0.1:7842
  token: "<paste-ZARAH_SERVER_TOKEN>"
```

Full reference (default values shown; `server:` is only used by `zarah serve`, and systemd installs read `/etc/zarah/server.env` instead):

```yaml
# Directory holding projects/, index.db, spool/, and sync-state.yaml
data_dir: ~/.local/share/zarah

# Stable machine identifier written into events (defaults to sanitized hostname)
machine_id: workstation-01

# Token ceilings for state.md (4 UTF-8 bytes per token estimate)
token_budget: 1500
global_token_budget: 500
include_global: true

# Deterministic deduplication and TTL compaction settings
dedup_threshold: 0.85
wip_ttl_days: 14
dead_end_ttl_days: 90

# Optional HTTP/REST sync client settings
sync:
  enabled: false
  server_url: http://127.0.0.1:7842
  token: ""
  timeout_ms: 1500

# Optional HTTP/REST sync daemon settings
server:
  listen: 127.0.0.1:7842
  token: ""
  auto_commit: true
  commit_interval_sec: 30
  web_enabled: false
```

Supported environment overrides:

```bash
export ZARAH_CONFIG=~/.config/zarah/config.yaml
export ZARAH_DATA_DIR=~/.local/share/zarah
export ZARAH_MACHINE_ID=workstation-01
export ZARAH_TOKEN_BUDGET=1500
export ZARAH_GLOBAL_TOKEN_BUDGET=500
export ZARAH_SYNC_ENABLED=true
export ZARAH_SERVER_URL=http://10.8.0.1:7842
export ZARAH_SYNC_TOKEN="replace-with-at-least-32-random-bytes"
export ZARAH_SERVER_TOKEN="replace-with-at-least-32-random-bytes"
export ZARAH_NO_SSH_CONFIG=1
```

## Project Layout

```text
zarah/
├── cmd/zarah/           # CLI entry point (main package)
└── internal/            # Core store, index, MCP, hooks, plugins, bootstrap, handoff, spool, sync, server, web
target/                  # Compiled binaries (target/debug/, target/release/, git-ignored)
dist/                    # Debian packages (git-ignored)
.make/                   # Build, test, install, and packaging scripts
.github/workflows/       # GitHub Actions CI workflow (quality, race, coverage, .deb)
specs/                   # Architectural specifications
docs/                    # Bilingual technical guides
```

## Development

```bash
make build             # Debug build into target/debug/zarah
make build-linux       # Static release build into target/release/zarah
make test              # Run all tests
make quality           # Format, vet, and test
make install           # Install release binary to ~/.local/bin
make uninstall         # Remove binary from ~/.local/bin
make package           # Build zarah and zarah-server .deb packages into dist/
make install-system    # Install binary to /usr/local/bin (sudo only if needed)
make uninstall-system  # Remove binary from /usr/local/bin (sudo only if needed)
make deploy HOST=<ip>  # Build and deploy/upgrade zarah-server .deb over SSH
```

GitHub Actions CI (`.github/workflows/ci.yml`) runs `make quality`, `go test -race ./...`, `./.make/check-coverage.sh` (≥ 80% coverage on core packages), and `.deb` packaging verification.

## License

This project is licensed under the MIT License — see [LICENSE](LICENSE) for details.
