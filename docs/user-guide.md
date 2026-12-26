# User Guide

This guide covers daily memory workflows, step-by-step multi-machine server setup, and ongoing operations and maintenance for zarah.

## Daily Memory Workflow

### Choosing the Right Event Type

Use `zarah append` (or the `memory_append` MCP tool) to record concise, single-fact engineering notes (max 1,024 UTF-8 bytes per entry):

- **`DECISION`**: durable architecture, library, convention, or tooling choices (evicted last; cap 25).
- **`WIP`**: active work in progress (expires after 14 days; cap 10).
- **`NEXT`**: concrete next step for the next session (cap 10).
- **`DEAD_END`**: approach that failed and should not be retried (expires after 90 days; cap 15).

```bash
zarah append --type DECISION --tag sqlite "Use modernc.org/sqlite for static CGO_ENABLED=0 builds"
zarah append --type WIP --tag auth "Refactoring session cookie verification to SHA-256 digest"
zarah append --type NEXT --tag auth "Add rate-limiting tests for POST /zarah/login"
zarah append --type DEAD_END --tag sqlite "Avoid CGO sqlite3 driver for cross-compiled releases"
```

### Replacing Active Items with `--supersedes`

When a decision or task changes, inspect the current UUIDv7 IDs and replace the old item deterministically with `--supersedes`:

```bash
zarah state --project . --json
zarah append --type DECISION --tag http --supersedes 0194b8c2-7f1a-7000-8000-1a2b3c4d5e6f "Bind zarah-server to 127.0.0.1:7842 by default"
```

The superseded item leaves active `state.md` immediately while remaining preserved in the append-only daily log under `log/YYYY-MM-DD.md`.

### Expiring and Retracting Events

Attach an optional per-event expiration to any appended note using `--expires` (`YYYY-MM-DD`, `<N>d` between `1` and `3650`, or an RFC3339 UTC timestamp):

```bash
zarah append --type DECISION --tag migration --expires 7d "Temporary compatibility shim"
zarah append --type NEXT --tag release --expires 2027-01-31 "Remove legacy v1 endpoint"
```

To remove an active item immediately without editing `state.md`, append a logical `RETRACT` tombstone with `zarah forget`:

```bash
zarah forget 0194b8c2-7f1a-7000-8000-1a2b3c4d5e6f --reason "Superseded by new design"
```

The target leaves `state.md` immediately, the FTS5 index updates, and the `RETRACT` record stays in the append-only daily log and syncs cleanly across machines when `sync.enabled: true`.

### Cross-Project Preferences with `--global`

Store durable developer preferences (language, coding style, environment invariants) under the reserved `_global` scope (500-token ceiling):

```bash
zarah append --global --type DECISION --tag style "Prefer concise idiomatic Go with wrapped errors"
zarah state --global
```

Keep repository-specific facts inside the project scope so `_global` stays compact across all repositories.

### Searching History with FTS5

`zarah search` queries the derived SQLite FTS5 index with BM25 ranking combined with deterministic recency decay and an active-state boost:

```bash
zarah search "sqlite"
zarah search "auth*" --type DECISION --limit 10
zarah search "sqlite" --tag sqlite --tag arch --since 2026-01-01 --until 2026-12-31
zarah search "sqlite" --raw --limit 10
zarah search "cookie" --all
zarah search "style" --global
```

Use trailing `*` for prefix matching, repeatable `--tag` (AND semantics), inclusive `--since`/`--until` bounds (`YYYY-MM-DD` or RFC3339 UTC), `--raw` to restore pure BM25 order without recency decay, `--all` to search across every local project, `--global` to restrict results to `_global`, and `--type` to filter by event type.

To inspect the full supersession and retraction chain containing any event UUIDv7:

```bash
zarah history 0194b8c2-7f1a-7000-8000-1a2b3c4d5e6f
zarah history 0194b8c2-7f1a-7000-8000-1a2b3c4d5e6f --json
```

Each node is ordered oldest-to-newest and labeled `active`, `superseded`, `retracted`, or `archived`.

### Pinning Remote-Less Repositories

Repositories with a Git `origin` remote are identified deterministically across machines regardless of checkout path. OpenSSH host aliases defined in `~/.ssh/config` (for example `git@github-work:org/repo.git`) are expanded automatically via `ssh -G` to their canonical hostname and port so different workstations share the same `repo_id` (set `ZARAH_NO_SSH_CONFIG=1` to disable alias lookup). For local-only repositories without a remote, pin a stable identifier in `.zarah-id`:

```bash
zarah id --project . --pin
cat .zarah-id
```

Do not put `_global` inside `.zarah-id`; that identifier is reserved for cross-project developer preferences.

## Multi-Machine Setup Walkthrough

### Build and Install the Server Package

On a build machine with Go 1.24+ and `dpkg-deb`, compile the static Linux binary and generate both `.deb` packages:

```bash
make build-linux
make package
```

Copy `dist/zarah-server_<version>_<arch>.deb` to your server host and install it:

```bash
sudo dpkg -i dist/zarah-server_*.deb
sudo systemctl status zarah
```

The package creates the `zarah` system user, prepares `/var/lib/zarah` (`0750`), installs the hardened systemd unit at `/lib/systemd/system/zarah.service`, and auto-generates a 32-byte hex `ZARAH_SERVER_TOKEN` in `/etc/zarah/server.env` (`0600`).

To automate remote `.deb` installs and upgrades over SSH (preserving `/etc/zarah/server.env` with `--force-confold`), use `make deploy`:

```bash
# First install overriding listen address and enabling the Web console
make deploy HOST=<server-ip> LISTEN=<server-ip>:7842 WEB=1

# Routine upgrade preserving existing server.env
make deploy HOST=<server-ip>
```

### Configure `/etc/zarah/server.env`

By default, `zarah-server` binds safely to `127.0.0.1:7842` with the Web console disabled. Inspect the generated configuration:

```bash
sudo cat /etc/zarah/server.env
```

Choose how workstations will reach the server:

- **VPN interface** (WireGuard, Tailscale, OpenVPN, ZeroTier): set `ZARAH_LISTEN=10.8.0.1:7842` (replace with your server's VPN IP).
- **TLS reverse proxy** (Caddy, nginx, Traefik): keep `ZARAH_LISTEN=127.0.0.1:7842` and terminate HTTPS in front of it.

Apply any edits by restarting the service:

```bash
sudo systemctl restart zarah
curl -sf http://127.0.0.1:7842/v1/health
```

If you change `ZARAH_DATA_DIR`, also update `ReadWritePaths` in a systemd drop-in (`sudo systemctl edit zarah.service`).

### Configure Workstations

On each workstation, install `zarah` (`make install` or `sudo dpkg -i dist/zarah_*.deb`) and generate a minimal `0600` config with `zarah init`:

```bash
zarah init --server-url http://10.8.0.1:7842 --token-stdin
```

`zarah init` writes only non-default overrides atomically with mode `0600`, verifies `/v1/health` and `/v1/status` (skip with `--no-verify`), refuses to overwrite an existing file without `--force`, and never prints the token. The resulting `~/.config/zarah/config.yaml` looks like:

```yaml
sync:
  enabled: true
  server_url: http://10.8.0.1:7842
  token: "<paste-ZARAH_SERVER_TOKEN>"
```

All other options (`data_dir`, `machine_id`, `include_global`, `sync.timeout_ms`, token ceilings, and TTLs) inherit built-in defaults and only need to be added if you want to override them.

If you create or edit the file manually, protect it because it holds your bearer token:

```bash
chmod 600 ~/.config/zarah/config.yaml
```

### Bootstrap and Sync

Seed an existing repository locally, then push and pull both project and global memory:

```bash
zarah bootstrap --project .
zarah sync --project . --json
zarah sync --global --json
```

Once `sync.enabled: true` is configured, `zarah append`, `memory_append`, `zarah bootstrap`, and `session-end` hooks automatically enqueue new events in the offline spool.

### Enable the Optional Web Console

To enable the embedded read-only Web console at `/zarah/`, set `ZARAH_EXTRA_ARGS` in `/etc/zarah/server.env`. By default timestamps display in the server's local timezone (`time.Local`); override it with `--timezone <IANA>`, `ZARAH_TIMEZONE`, or `server.timezone` in `config.yaml`:

```env
ZARAH_EXTRA_ARGS="--web"
ZARAH_TIMEZONE=America/Sao_Paulo
```

Restart the daemon and sign in using the value of `ZARAH_SERVER_TOKEN`:

```bash
sudo systemctl restart zarah
```

Open `http://127.0.0.1:7842/zarah/` (or your HTTPS reverse proxy URL). Under TLS or `X-Forwarded-Proto: https`, session cookies automatically include the `Secure` attribute.

You can also open the console directly from any configured workstation with `zarah ui`:

```bash
zarah ui
zarah ui --project .
zarah ui --print
```

## Operations and Maintenance

### Running Diagnostics with `zarah doctor`

Run a read-only diagnostic pass over config permissions, resolved `repo_id`, SQLite FTS5 index health, spool status, installed plugins, and remote server connectivity/auth:

```bash
zarah doctor --project .
zarah doctor --no-remote
zarah doctor --json
```

### Listing and Removing Local Projects

List stored local projects with revisions, token usage, and last update timestamps:

```bash
zarah projects list
zarah projects list --json
```

Remove a stale or test project directory safely (requires `--yes`, refuses to remove `_global`, and automatically reindexes FTS5):

```bash
zarah projects rm <repo-id> --yes
```

### Backing Up `/var/lib/zarah`

The authoritative store on the server is a standard Git repository tracking only `projects/`. Create a portable backup using `git bundle` or an archive:

```bash
sudo -u zarah git -C /var/lib/zarah bundle create /tmp/zarah-backup.bundle --all
sudo mv /tmp/zarah-backup.bundle /backup/zarah-$(date +%F).bundle
```

You can also mirror `/var/lib/zarah` with `git clone --bare` to off-host storage. SQLite (`index.db`) is strictly derived and can always be rebuilt via `zarah reindex --full`.

### Diagnosing Corrupt and Rejected Spool Entries

Check offline queue health at any time:

```bash
zarah spool status --json
```

When `corrupt` or `rejected` is non-zero, inspect the quarantined files under `~/.local/share/zarah/spool/`:

```bash
ls -la ~/.local/share/zarah/spool/corrupt/
ls -la ~/.local/share/zarah/spool/rejected/
cat ~/.local/share/zarah/spool/rejected/<event-id>.reason.txt
```

Fix the root cause (for example schema mismatch or oversized payload), re-append a valid event if needed, and remove resolved files from `corrupt/` or `rejected/`.

### Rotating `ZARAH_SERVER_TOKEN`

Generate a new random token of at least 32 bytes:

```bash
openssl rand -hex 32
```

Update `ZARAH_SERVER_TOKEN` in `/etc/zarah/server.env` (preserving mode `0600`), restart the server, and update `sync.token` in `~/.config/zarah/config.yaml` on each workstation:

```bash
sudo chmod 600 /etc/zarah/server.env
sudo systemctl restart zarah
```

During rotation, workstations whose token has not yet been updated receive `401 Unauthorized` and safely retain pending events in their local spool until updated.

### Monotonic `.deb` Upgrades

When no Git tag exists, `make package` produces monotonically increasing Debian versions (`0.1.0+git.<commit-count>.<short-hash>`). Upgrade in place without losing configuration:

```bash
sudo dpkg -i dist/zarah-server_<new-version>_<arch>.deb
sudo systemctl status zarah
```

Because `/etc/zarah/server.env` is registered as a Debian conffile, `dpkg` preserves your existing token and listen address across upgrades.

### Restoring `.zarah.bak` Plugin Backups

Before modifying an existing user config file (`~/.claude.json`, `~/.claude/settings.json`, `~/.codex/config.toml`, `~/.cursor/mcp.json`, `~/.cursor/hooks.json`), `zarah plugin install` creates a one-time `<file>.zarah.bak` backup with mode `0600`. To revert a file completely:

```bash
cp ~/.claude/settings.json.zarah.bak ~/.claude/settings.json
```

Alternatively, run `zarah plugin uninstall <tool>` to remove only zarah-managed entries while keeping your other settings intact.
