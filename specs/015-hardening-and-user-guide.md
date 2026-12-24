# 015 — Hardening, Post-Release Alignment, and User Guide

- Status: `implementing`
- Depends on: `001, 002, 003, 004, 005, 006, 007, 008, 009, 010, 011, 012, 013, 014`

## Goal

Close every security, concurrency, data-integrity, performance, packaging, and hygiene defect found in the post-`014` project review, align specs `000`–`014` with post-`014` changes, fix broken commands and agent snippets across `README*.md` and `docs/`, and publish a bilingual user guide (`docs/user-guide.md` and `docs/user-guide-PT.md`) with `index` and `spool` test coverage at or above 80%.

## Invariants

Inherited from [000-constitution.md](000-constitution.md):

- Zero new external dependencies in `go.mod` (`gopkg.in/yaml.v3` and `modernc.org/sqlite` remain the sole direct dependencies); `CGO_ENABLED=0` static Linux builds continue to succeed.
- Zero `panic` calls in `zarah/internal/`; `zarah/cmd/zarah/main.go` remains ≤ 50 lines.
- No import cycles: `zarah/internal/atomicfile` is a leaf package importing only Go standard library packages.
- All returned errors are wrapped with `fmt.Errorf("...: %w", err)` so `errors.Is` / `errors.As` work across layers.
- Core deterministic packages (`uuidv7`, `projectid`, `memory`, `index`, `spool`) achieve ≥ 80% statement coverage.
- Safe-by-default server posture: `zarah-server` binds `127.0.0.1:7842` with `--web` disabled by default until an operator explicitly opts in.
- Privacy boundary remains strict: raw transcripts, prompt histories, tool outputs, secrets, and arbitrary repo files are never read or persisted.
- Bilingual parity: `README.md` / `README-PT.md` and every `docs/*.md` / `docs/*-PT.md` pair have empty heading-level diffs; `*-PT.md` files never translate code blocks, CLI commands, file paths, or identifiers.
- `make quality` and `go test -race ./...` remain green after every completed task.

## Behavior

### 1. Workspace hygiene and Debian packaging (`zarah` & `zarah-server`)

- **Root `.gitignore`**: Anchor `/target/` and `/dist/` under the `GO` section while keeping the exact 76-character `====` banners (`SECRETS`, `GO`, `EDITORS`, `OS`) and `/zarah` + `!/zarah/` rules so `git check-ignore -v zarah/cmd/zarah/main.go` produces empty output.
- **Orphan nested checkout**: Remove the untracked local snapshot artifacts inside `zarah/` (`zarah/.git/`, `zarah/dist/`, `zarah/target/`) so only root build outputs live in `/target/` and `/dist/`.
- **Dual Debian packages in `.make/package.sh` and `Makefile`**:
  - Formalize building both `dist/zarah_<version>_<arch>.deb` (workstation CLI) and `dist/zarah-server_<version>_<arch>.deb` (self-contained systemd daemon with `Conflicts: zarah`, `Replaces: zarah`, `Recommends: git`, `/lib/systemd/system/zarah.service`, and conffile `/etc/zarah/server.env`).
  - Keep monotonic Debian versioning when no Git tag exists: `0.1.0+git.<commit-count>.<short-hash>[.dirty]`, and prefix non-digit manual `VERSION` values with `0.1.0+git.`.
  - Apply explicit `chmod 0755` to all staging directories in both packages (avoiding umask-dependent directory modes).
  - Update the `package` target help line in `Makefile` to describe both `.deb` packages (plural).
- **Safe-by-default `/etc/zarah/server.env`**:
  ```env
  # Bind locally by default. Change to a VPN interface IP (for example 10.8.0.1:7842)
  # or front with a TLS reverse proxy before exposing beyond localhost.
  ZARAH_LISTEN=127.0.0.1:7842
  # If ZARAH_DATA_DIR is changed, update ReadWritePaths in zarah.service (or a systemd drop-in).
  ZARAH_DATA_DIR=/var/lib/zarah
  ZARAH_COMMIT_INTERVAL=30
  # Add --web to enable the optional read-only Web console at /web/.
  ZARAH_EXTRA_ARGS=
  ZARAH_SERVER_TOKEN=
  ```
- **Leak-free `postinst` token generation**:
  - Do not pass `${TOKEN}` on the `sed` command line (which exposes the secret in `/proc/<pid>/cmdline`).
  - Rewrite `/etc/zarah/server.env` atomically under `umask 077` using a temporary file in `/etc/zarah/` (reading line by line with shell built-ins or `awk` reading `ENVIRON["ZARAH_GEN_TOKEN"]` rather than argv), ensuring mode `0600` before `mv` into place.

### 2. Shared leaf atomic file package (`zarah/internal/atomicfile`)

Create `zarah/internal/atomicfile` importing only the Go standard library:

```go
package atomicfile

// Write atomically writes data to path with explicit mode perm, creating parent
// directories if needed and fsyncing both file and parent directory.
func Write(path string, data []byte, perm os.FileMode) error

// WritePreservingMode atomically writes data to path, preserving the existing
// file's mode bits via os.Stat when path exists, or using defaultPerm otherwise.
func WritePreservingMode(path string, data []byte, defaultPerm os.FileMode) error
```

- Uses `os.CreateTemp(dir, ".zarah-*.tmp")`, cleans up the temp file on any error, calls `Write`, `Chmod`, `Sync`, `Close`, `os.Rename`, and `syncDir(dir)`.
- Migrate all six duplicate implementations (`projectid`, `memory`, `spool`, `handoff`, `syncclient`, `plugins`) to call `atomicfile`.

### 3. Configuration, ProjectID, and CLI correctness

- **`zarah/internal/config`**:
  - Export `ExpandHomePath(raw string) (string, error)`: expands exact `"~"` to `os.UserHomeDir()` and prefix `"~/"` to `filepath.Join(home, raw[2:])`; leaves all other paths untouched.
  - Apply `ExpandHomePath` to `cfg.DataDir` after YAML decode and `ZARAH_DATA_DIR` env override.
  - Update `Config.Validate()`:
    - Reject empty/whitespace `DataDir`: `strings.TrimSpace(c.DataDir) == ""` → `"data_dir cannot be empty"`.
    - Reject `NaN` and out-of-range `DedupThreshold`: `if !(c.DedupThreshold > 0 && c.DedupThreshold <= 1)` → existing range error.
- **`zarah/internal/projectid`**:
  - In `readZarahIDFile`, reject reserved `_global` (`strings.TrimSpace(raw) == GlobalRepoID`) with `*InvalidZarahIDError`.
- **`zarah/internal/cli`**:
  - `loadConfig`: apply `config.ExpandHomePath` to `--data-dir` flag override as well.
  - `cmd_memory.go` (`zarah append ... -`): read stdin via `io.LimitReader(stdin, memory.MaxEventContentBytes+1)`; if length exceeds `memory.MaxEventContentBytes` (1,024 bytes), return exit code `2` with an explicit size error.
  - `cmd_handoff.go` (`zarah handoff write`): return exit code `2` only for validation/usage errors (empty/invalid fields, oversized input, invalid repo ID / `.zarah-id`), and exit code `1` for I/O, lock, or runtime failures.
  - `cmd_hook.go`: thread the real binary `version` from `cli.Run` into `runHook` → `makeHookSyncCallbacks` (never hardcoded `"dev"`), and pass an agent hint derived from `--format` (`"claude"` or `"antigravity"`; `""` for `text`/`json`) into `handoff.NewHookCallbacks` / `CaptureHandoff`.

### 4. Markdown store, log parser, and compaction integrity (`zarah/internal/memory`, `zarah/internal/spool`)

- **`MachineID` validation**:
  - Define canonical pattern `^[a-z0-9][a-z0-9._-]{0,63}$`.
  - Enforce in `spool.ValidateEvent` (rejecting spaces, newlines, `=`, `-->`, or invalid chars).
  - In `memory.FormatLogEntry` / `memory.AppendRequest.Validate`, reject or normalize empty/invalid `MachineID` so headers never contain whitespace or comment terminators.
- **Resilient `memory.ParseLogFile`**:
  - Only start a new event block when a line starting with `<!-- zarah:event ` also passes `parseLogHeaderLine(line, repoID)`. Literal mentions of `<!-- zarah:event ` inside event content are preserved as body text instead of breaking file parsing.
  - Preserve trailing `---` lines inside event content by stripping only the formatter-emitted separator block (the trailing blank line + `---` + blank line written by `FormatLogEntry`), or escaping literal delimiter lines deterministically on write/read round-trip so `Content` and `ContentHash` remain identical after parse.
- **Single `Revision` increment & converged `TokenEstimate`**:
  - Ensure `Store.Append` and `Store.AppendExactEvent` increment `doc.Frontmatter.Revision` exactly **once** (`+1`) per accepted event, even when `Compact()` evicts items.
  - Compute `TokenEstimate` (and re-check ceiling convergence) **after** setting the final `Revision` in both `memory.Compact` and `server/reconciler.go`, preventing `9 → 10` / `99 → 100` frontmatter digit-width drift.
- **`Store.AppendExactEvent` log parity**:
  - When `ev.ID` is **not** already present in the daily log file, always append `ev` to `log/YYYY-MM-DD.md` even if `ApplyEventToState` deduplicates it against active `state.md`. Only skip the log append when `ev.ID` already exists in the log. Return `deduped=true` when `ev.ID` already existed in the log.
- **Remove dead `StateItem.LastSeen` field**:
  - Remove unused `LastSeen` from `StateItem` and stop mutating it in `dedup.go` (TTL continues to be evaluated deterministically against `item.Timestamp`).
- **Strict `[tags:...]` parsing in `state.go`**:
  - Only strip a trailing ` [tags:<list>]` suffix when `<list>` is non-empty and every comma-separated tag matches `^[a-z0-9][a-z0-9._-]{0,31}$`.

### 5. SQLite FTS5 index concurrency, performance, and coverage (`zarah/internal/index`, `zarah/internal/cli/cmd_mcp.go`)

- **Pragma ordering in `index/schema.go`**:
  - Place `PRAGMA busy_timeout = 5000;` **first**, before `PRAGMA journal_mode = WAL;`.
- **Non-destructive `index.Open()` on busy locks**:
  - Distinguish transient lock errors (`SQLITE_BUSY`, `database is locked`, `sqlite: busy`) from genuine corruption/missing-table/`schema_version`-mismatch errors.
  - On transient busy errors, return an error without calling `removeDBFiles(dbPath)`. Recreate `index.db` only when corruption, missing required tables, or schema mismatch is confirmed.
- **Single shared `*index.Index` in `zarah mcp`**:
  - In `cli/cmd_mcp.go`, call `index.Open(cfg.DataDir)` once on startup, run `RebuildAll` if `needsRebuild`, pass the handle in `mcp.Options.Index`, and `defer idx.Close()`.
- **O(N) rebuild and targeted per-repo state indexing**:
  - During `RebuildAll`, clear `events_fts` / `applied_events` / `indexed_files` once in the transaction and insert log events without running per-row `DELETE FROM events_fts WHERE event_id = ?` full scans.
  - Add `func (idx *Index) UpsertStateFile(ctx context.Context, repoID string) error` to re-index only `projects/<repoID>/state.md` (and update its `indexed_files` entry) without scanning unrelated repositories on disk.
- **Coverage target**: Add tests covering `probeDB` corruption recovery, busy-error non-removal, `UpsertStateFile`, `RebuildAll`, `SyncIncremental`, and search filters to bring `zarah/internal/index` to **≥ 80%** statement coverage.

### 6. Spool security, concurrency, and coverage (`zarah/internal/spool`)

- **Strict UUIDv7 validation in `Queue.Ack` and `Queue.Reject`**:
  - Call `uuidv7.Parse(id)` before constructing any file path (`<id>.json` or `rejected/<id>.reason.txt`). Reject invalid or traversal IDs (e.g., `../../foo`) with a descriptive wrapped error without touching disk.
- **Concurrent-safe `Queue.List()`**:
  - If `os.ReadFile(path)` returns `os.ErrNotExist` (another process acknowledged and deleted the file between `ReadDir` and `ReadFile`), skip the entry silently instead of returning an error.
- **Coverage target**: Add tests covering `Ack`/`Reject` traversal rejection, `List` concurrent deletion, `Status`, `FromMemoryEvent`/`ToMemoryEvent` edge cases, and corrupt quarantine to bring `zarah/internal/spool` to **≥ 80%** statement coverage.

### 7. Sync client security, convergence, and ergonomics (`zarah/internal/syncclient`, `zarah/internal/cli/cmd_sync.go`, `zarah/internal/cli/sync_wiring.go`)

- **Sent-set validation in `DrainSpool`**:
  - Build a set of `event_id` values present in the outbound `chunk`. For every `res` in the server response, ignore/report error without calling `q.Ack` or `q.Reject` if `res.EventID` is not in the sent chunk set (or fails `uuidv7.Parse`).
- **Cross-repo identity validation**:
  - `applyPulledState`: reject if `doc.Frontmatter.RepoID != repoID`.
  - `PullAndApplyEvents`: reject if `se.RepoID != repoID` before calling `store.AppendExactEvent`.
  - `SyncHandoff`: reject if `remote.RepoID != repoID` before calling `handoff.WriteAtomic`.
- **Locked `sync-state.yaml` persistence**:
  - Add advisory `syscall.Flock` locking using `<data-dir>/sync-state.lock` around `LoadSyncState` / `SaveSyncState` (via a `WithSyncStateLock` or `UpdateSyncState(dataDir string, fn func(map[string]RepoSyncState) error) error` helper) to prevent lost updates between concurrent hooks and `zarah sync`.
- **Cursor progress guard in `PullAndApplyEvents`**:
  - If `resp.HasMore == true` and the resulting cursor does not strictly advance past the previous page's cursor (`nextCursor == "" || nextCursor <= prevCursor`), stop and return an explicit error (`"pull events stalled: server returned has_more without advancing cursor"`).
- **RFC3339 comparison in `SyncHandoff`**:
  - Parse `CreatedAt` with `time.Parse(time.RFC3339, ...)` (UTC) and compare `time.Time` values (`After` / `Before`) rather than raw strings. Reject invalid remote `CreatedAt` values.
- **`zarah sync --global` and hook sync parity**:
  - Add `--global` boolean flag to `zarah sync` (mutually exclusive with `--repo-id`; resolves to `_global`).
  - After `applyPulledState` succeeds in `zarah sync`, call `idx.UpsertStateFile(ctx, repoID)` when `idx != nil`.
  - In `makeHookSyncCallbacks`: within the single bounded `cfg.Sync.TimeoutMS` budget, best-effort pull `_global` state alongside the project state on `session-start` (when `cfg.IncludeGlobal` is true), pull remote `handoff.md` on `session-start` if newer and unconsumed, and push local `handoff.md` on `session-end` if present. Failures remain non-blocking and emit concise warnings to `stderr`.

### 8. Sync server, reconciler, and GitRepo hardening (`zarah/internal/server`, `zarah/internal/gitrepo`)

- **HTTP server timeouts and limits**:
  - Configure `ReadHeaderTimeout: 10 * time.Second`, `ReadTimeout: 30 * time.Second`, `WriteTimeout: 30 * time.Second`, `IdleTimeout: 60 * time.Second`, and `MaxHeaderBytes: 1 << 20` on `http.Server` in `server.ListenAndServe`.
- **Length-independent constant-time auth**:
  - In `requireAuth`, compute `sha256.Sum256(provided)` and `sha256.Sum256(expected)` and compare digests via `subtle.ConstantTimeCompare` so token length is never leaked by timing.
- **Strict `PUT /v1/projects/{repoID}/handoff` validation and UTC LWW**:
  - Validate `CreatedAt` and `ExpiresAt` with `time.Parse(time.RFC3339, ...)` (returning `400 Bad Request` on invalid timestamps).
  - Enforce `handoff` field limits (`FromAgent` ≤ 64 UTF-8 bytes, `Summary` / `NextStep` within `handoff.MaxFieldBytes`, `Branch` within limit) and reject secret patterns.
  - Compare `newTime.Before(existingTime)` in UTC instead of lexicographical string comparison.
- **`POST /v1/search` body handling**:
  - Return `413 Request Entity Too Large` when `http.MaxBytesError` is returned, and reject trailing JSON data after the first object with `400 Bad Request`.
- **Targeted reconciler indexing**:
  - Replace `r.idx.SyncIncremental(ctx)` in `reconciler.ApplyBatch` (`reconciler.go`) with targeted updates for the modified `repoID` only: `UpsertEvent` for each newly applied record followed by `UpsertStateFile(ctx, repoID)`. Never scan or hash unrelated repositories' files inside a push request.
- **`gitrepo.CommitWorker.Flush` retry-on-failure & atomic `.gitignore`**:
  - Snapshot `totalEvents` and `dirtyRepos` under mutex before calling `w.repo.CommitProjects`. Only clear them after `CommitProjects` succeeds; if it fails, merge the snapshot back into pending state (preserving newly dirtied counts) so the next tick or `Shutdown` retries.
  - Write `.gitignore` in `ensureGitignore` using `atomicfile.Write` with mode `0o644` and propagate read errors other than `os.ErrNotExist`.

### 9. Web console security and consistency (`zarah/internal/web`)

- **Path-only traversal rejection**:
  - In `rejectTraversal`, inspect the path portion of `r.RequestURI` (before `?`), `r.URL.Path`, and `r.URL.RawPath` for `..` / `%2e%2e` (case-insensitive). Allow legitimate query strings containing `..` (for example `/web/search?q=v1..v2`).
- **Handoff-only project page**:
  - In `handleProject`, if `c.store.LoadState(repoID)` returns `ok == false` **but** `c.activeHandoff(repoID) != nil`, render the project view with empty state sections and the active handoff card instead of returning `404 Not Found`.
- **Buffered template rendering & non-nil request**:
  - In `renderPage`, execute templates into a `bytes.Buffer`; only call `w.WriteHeader(status)` and write the buffer when rendering succeeds (returning `500` cleanly on template error).
  - Pass the real `*http.Request` (never `nil`) to `http.NotFound(w, r)`.
- **Session authentication hardening (`auth.go`)**:
  - Read login token using `r.PostFormValue("token")` (never query string `?token=`).
  - Set `Secure: true` on `zarah_session` cookie (both login and logout) when `r.TLS != nil` or `strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")`.
  - Compare `sha256.Sum256(provided)` against `sha256.Sum256(expected)` with `subtle.ConstantTimeCompare`.
  - Add an in-memory per-client-IP rate limiter for `POST /web/login` (max 10 failed attempts per 1-minute sliding window, returning `429 Too Many Requests` with `Retry-After` header).

### 10. Plugins, Bootstrap, and Handoff hardening

- **`zarah/internal/plugins`**:
  - Use `atomicfile.WritePreservingMode` in `writeManagedFile` and `uninstall*` helpers so existing `0600` user config files (`~/.claude.json`, `~/.codex/config.toml`, `~/.cursor/mcp.json`) keep their permissions.
  - Quote `binPath` safely (POSIX single-quote escaping or `strconv.Quote` when containing spaces/shell metacharacters) in hook command strings generated by `antigravity.go`, `claude.go`, `gemini.go`, and `cursor.go`.
  - Remove unused `antigravityManifest` struct in `antigravity.go`.
- **`zarah/internal/bootstrap/secrets.go`**:
  - Replace bare substring `"sk-"` with word-boundary regex `\bsk-[A-Za-z0-9_-]{16,}` so words like `disk-usage`, `task-list`, `flask-app`, and `mask-id` are not falsely dropped.
  - Add secret patterns: `github_pat_`, `ghu_`, `ghs_`, `ghr_`, `glpat-`, `ASIA[0-9A-Z]{16}`, `xox[bpas]-`, `AIza[0-9A-Za-z_-]{20,}`, `secret=`, `authorization: bearer`, and URL credentials `://[^/\s:@]+:[^/\s@]+@`.
  - In `readFileBounded`, resolve symlinks via `filepath.EvalSymlinks(path)` and check `IsSensitiveFile` on both the original path and the resolved target path.
- **`zarah/internal/handoff`**:
  - Truncate `FromAgent` on a valid UTF-8 rune boundary (max 64 bytes), never slicing mid-rune.
  - Sanitize `\r`, `\n`, and `-->` from `FromAgent` and `Branch` in `FormatContextBlock`.
  - Apply `bootstrap.ContainsSecret` (or a shared leaf secret-check helper without introducing import cycles) to reject/redact secret patterns in `Summary` and `NextStep`. If placed in a shared helper, keep import hierarchy acyclic (`handoff` and `bootstrap` must not cycle).

### 11. Post-`014` specification alignment

Apply concise updates to existing specs so they accurately reflect the implemented codebase and `015`:

- `000-constitution.md`: note `zarah-server` `.deb` package and `zarah/internal/atomicfile` leaf package in workspace/packaging sections.
- `002-test-infrastructure.md`: document dual `.deb` output (`zarah` + `zarah-server`) and monotonic Debian version fallback `0.1.0+git.<count>.<short-hash>[.dirty]`.
- `007-lifecycle-hooks.md`: add `OnAppend` field to `hooks.SyncHooks` and `agent` hint pass-through.
- `008-agent-plugins.md`: document `zarah plugin uninstall --dry-run` and `zarah plugin export --json`.
- `009-repo-bootstrap.md`: document `Options.OnAppend` spool enqueue wiring when `sync.enabled: true`.
- `010-cross-agent-handoff.md`: document `os.Stat` fast-path avoiding empty `projects/<repo-id>/` and `.lock` creation on missing handoff reads.
- `011-offline-spool-and-sync-client.md`: include `zarah bootstrap` in the spool wiring list and document `--global`, cross-repo validation, `sync-state.lock`, and hook `_global`/handoff sync.
- `012-sync-server.md`: document `zarah-server` systemd `.deb` packaging, `countProjects` ignoring empty lock-only directories, targeted reconciler indexing, HTTP timeouts, and RFC3339 handoff LWW.
- `013-web-console.md`: document dashboard filtering of empty lock-only dirs, handoff-only project view, path-only traversal check, `Secure` cookie, and login rate limit.
- `014-documentation.md`: cross-reference `docs/user-guide.md` / `docs/user-guide-PT.md` introduced by `015`.

### 12. Documentation fixes and bilingual User Guide

- **Fix broken commands and outdated content across existing docs (EN + PT-BR)**:
  - `README.md` / `README-PT.md`:
    - Change `zarah search --query "sqlite"` → `zarah search "sqlite"`.
    - Change `zarah plugin export claude --out ...` → `zarah plugin export --tool claude --out ...`.
    - Document `zarah sync --global`.
    - Document dual `.deb` packaging including `zarah-server` (`dpkg -i dist/zarah-server_*.deb`, `/etc/zarah/server.env`, `systemctl status zarah`), safe default `127.0.0.1:7842`, and link to `docs/user-guide.md` / `docs/user-guide-PT.md`.
    - Confirm `data_dir: ~/.local/share/zarah` works cleanly once `ExpandHomePath` ships.
    - Verify `git clone` URL matches the repository remote (`github.com/carlosrabelo/zarah` vs `github.com/carlosrabelo-ai/zarah`).
  - `docs/architecture.md` / `docs/architecture-PT.md`:
    - Align the `systemd` unit example with the actual hardened unit packaged in `.make/package.sh` (`User=zarah`, `Group=zarah`, `EnvironmentFile=/etc/zarah/server.env`, `NoNewPrivileges=true`, `PrivateTmp=true`, `ProtectSystem=strict`, `ProtectHome=true`, `ReadWritePaths=/var/lib/zarah`).
    - Document `zarah-server` `.deb`, monotonic Debian versioning, `bootstrap` spool enqueueing, and `handoff` no-empty-dir fast-path.
  - `docs/mcp-and-hooks.md` / `docs/mcp-and-hooks-PT.md`:
    - Change `zarah plugin export <tool> --out ...` → `zarah plugin export --tool <tool> --out ...`.
    - Change `--scope project` → `--scope workspace`.
    - Fix Claude Code manual config: `mcpServers` in `~/.claude.json` (or `<project>/.mcp.json`), hooks in `~/.claude/settings.json` using `"Stop"` (not `"SessionEnd"`) with `"timeout": 5`.
    - Fix Antigravity workspace path to `<project>/.agents/plugins/zarah/` and document `mcp_config.json` + `hooks.json`.
    - Complete Cursor (`hooks.json`), Gemini CLI (`hooks.json`), and Codex CLI (managed `AGENTS.md` block) snippets to match `internal/plugins/`.
- **Create `docs/user-guide.md` and `docs/user-guide-PT.md`** with identical heading structure covering:
  1. **Daily Memory Workflow**: when to record `DECISION`, `WIP`, `NEXT`, and `DEAD_END`; updating items with `--supersedes`; managing cross-project preferences with `--global`; FTS5 search (`--all`, `--global`, `--type`, prefix `*`); pinning remote-less repos with `zarah id --pin`.
  2. **Multi-Machine Setup Walkthrough**: build and install `zarah-server_*.deb` on the server → inspect/configure `/etc/zarah/server.env` (VPN IP or TLS proxy, auto-generated token) → configure `~/.config/zarah/config.yaml` on workstations → run `zarah bootstrap` → run `zarah sync` and `zarah sync --global` → enable/access `--web`.
  3. **Operations and Maintenance**: backing up `/var/lib/zarah` Git history, diagnosing `spool/corrupt/` and `spool/rejected/*.reason.txt`, rotating `ZARAH_SERVER_TOKEN`, monotonic `.deb` upgrades, and restoring `.zarah.bak` plugin backups.

## Acceptance

- **Automated tests**:
  - `zarah/internal/atomicfile/atomicfile_test.go`: `TestWriteAtomic`, `TestWritePreservingMode` (verifies `0600` preserved).
  - `zarah/internal/config/config_test.go`: `TestExpandHomePath`, `TestValidateRejectsNaNAndEmptyDataDir`.
  - `zarah/internal/projectid/projectid_test.go`: `TestZarahIDRejectsGlobal`.
  - `zarah/internal/cli/cmd_memory_test.go`, `cmd_handoff_test.go`, `cmd_hook_test.go`, `cmd_sync_test.go`, `cmd_mcp_test.go`: stdin limit exit `2`, handoff I/O exit `1`, hook real version + agent hint, `zarah sync --global`, MCP shared index reuse.
  - `zarah/internal/memory/log_test.go`, `store_test.go`, `state_test.go`, `compact_test.go`: literal `<!-- zarah:event ` and trailing `---` round-trip, `MachineID` validation, single `+1` revision on eviction, `9 → 10` token estimate convergence, `AppendExactEvent` log parity, strict `[tags:...]` parsing.
  - `zarah/internal/index/index_test.go`: `TestOpenBusyDoesNotDeleteDB`, `TestUpsertStateFile`, `TestRebuildAllNoPerRowDelete`, and coverage ≥ 80%.
  - `zarah/internal/spool/spool_test.go`: `TestAckRejectValidateUUIDv7`, `TestListIgnoresConcurrentDelete`, and coverage ≥ 80%.
  - `zarah/internal/syncclient/client_test.go`: `TestDrainSpoolRejectsUnknownEventID`, `TestCrossRepoValidation`, `TestPullEventsStallError`, `TestSyncStateFlock`, `TestSyncHandoffRFC3339LWW`.
  - `zarah/internal/server/server_test.go`, `reconciler_test.go`: `TestRequireAuthConstantTimeDigest`, `TestPutHandoffRFC3339ValidationAndLWW`, `TestPostSearch413AndTrailingJSON`, `TestReconcilerTargetsSingleRepo`.
  - `zarah/internal/gitrepo/gitrepo_test.go`: `TestCommitWorkerRetainsDirtyOnFailure`, `TestEnsureGitignoreAtomic`.
  - `zarah/internal/web/web_test.go`: `TestSearchQueryWithDoubleDotAllowed`, `TestHandoffOnlyProjectRenders200`, `TestLoginPostFormOnlyAndSecureCookie`, `TestLoginRateLimit429`.
  - `zarah/internal/plugins/plugins_test.go`: `TestMergePreservesFileMode0600`, `TestHookCommandQuotesBinPathWithSpaces`.
  - `zarah/internal/bootstrap/bootstrap_test.go`: `TestSecretsNoFalsePositiveOnWords`, `TestSecretsDetectsModernTokens`, `TestReadFileBoundedBlocksSensitiveSymlink`.
  - `zarah/internal/handoff/handoff_test.go`: `TestFromAgentUTF8SafeTruncation`, `TestFormatContextBlockSanitizesHeader`, `TestCaptureFiltersSecrets`.
- **Coverage & race checks**:
  - `go test -cover ./zarah/internal/uuidv7 ./zarah/internal/projectid ./zarah/internal/memory ./zarah/internal/index ./zarah/internal/spool` reports ≥ 80% for every listed package.
  - `go test -race ./...` exits `0`.
  - `make quality` exits `0`.
- **Packaging checkpoint**:
  - `make build-linux && make package` produces both `dist/zarah_*.deb` and `dist/zarah-server_*.deb` with monotonic `0.1.0+git.<count>.<hash>` versions.
  - Extracting `/etc/zarah/server.env` from `dist/zarah-server_*.deb` confirms `ZARAH_LISTEN=127.0.0.1:7842` and empty `ZARAH_EXTRA_ARGS=`.
  - `dpkg-deb -c dist/zarah-server_*.deb` confirms `0755` directory modes and `0600` on `/etc/zarah/server.env`.
  - `git check-ignore -v zarah/cmd/zarah/main.go` prints nothing; `git status --short` shows no stray nested repo artifacts.
- **Documentation parity checkpoints** (all produce empty diff):
  - `diff <(grep '^#' README.md) <(grep '^#' README-PT.md)`
  - `diff <(grep '^#' docs/architecture.md) <(grep '^#' docs/architecture-PT.md)`
  - `diff <(grep '^#' docs/mcp-and-hooks.md) <(grep '^#' docs/mcp-and-hooks-PT.md)`
  - `diff <(grep '^#' docs/user-guide.md) <(grep '^#' docs/user-guide-PT.md)`
  - Manual command sanity check: `zarah search "sqlite"` and `zarah plugin export --tool claude --out <tmp>` succeed; zero occurrences of `search --query`, `plugin export claude`, or `--scope project` remain in `README*.md` or `docs/`.

## Out of scope

- Adding new diagnostic subcommands such as `zarah doctor` or `zarah status` (deferred to a future spec).
- Splitting every existing file in `zarah/internal/` strictly under 200 lines beyond files modified by this spec.
- Multi-user authentication, OAuth, or write-capable Web console features.

## Tasks

Check a box only in the change that implements that task. One change implements one task and stops. Set this spec to `done` in [INDEX.md](INDEX.md) only when every box is checked. Prefer one git commit per task. Keep each task atomic — do not join independent deliverables with "and".

- [x] 015.1 Workspace hygiene — anchor `/target/` and `/dist/` in `.gitignore`, remove orphan nested `zarah/.git/`, `zarah/dist/`, and `zarah/target/`, and verify `git check-ignore -v zarah/cmd/zarah/main.go` is empty.
- [x] 015.2 Harden Debian packaging — update `.make/package.sh` so `zarah-server` defaults to `ZARAH_LISTEN=127.0.0.1:7842` and empty `ZARAH_EXTRA_ARGS=`, remove token argv leak in `postinst` with atomic `0600` rewrite, verify dir modes, and update the `package` help text in `Makefile`.
- [x] 015.3 Extract `zarah/internal/atomicfile` — add leaf package with `Write` and `WritePreservingMode` plus unit tests, and migrate duplicate atomic write helpers in `projectid`, `memory`, `spool`, `handoff`, `syncclient`, and `plugins`.
- [x] 015.4 Fix `config`, `projectid`, and CLI validation — add `ExpandHomePath` (`~`/`~/`), reject `NaN`/empty `DataDir`, reject `_global` in `.zarah-id`, bound `zarah append -` stdin to 1,024 bytes, fix `handoff write` exit codes (`1` vs `2`), and pass real `version` + agent hint in `cmd_hook.go`.
- [ ] 015.5 Harden `memory` store and log parser — validate `MachineID` (`^[a-z0-9][a-z0-9._-]{0,63}$`), ignore invalid `<!-- zarah:event ` lines in body, preserve trailing `---`, fix double `Revision` bump and `9 → 10` `TokenEstimate`, ensure `AppendExactEvent` log parity, remove dead `StateItem.LastSeen`, and enforce strict `[tags:...]` parsing.
- [x] 015.5 Harden `memory` store and log parser — validate `MachineID` (`^[a-z0-9][a-z0-9._-]{0,63}$`), ignore invalid `<!-- zarah:event ` lines in body, preserve trailing `---`, fix double `Revision` bump and `9 → 10` `TokenEstimate`, ensure `AppendExactEvent` log parity, remove dead `StateItem.LastSeen`, and enforce strict `[tags:...]` parsing.
- [ ] 015.6 Harden `index` and raise coverage — put `PRAGMA busy_timeout = 5000;` first, avoid deleting `index.db` on `SQLITE_BUSY`, reuse one `*index.Index` in `zarah mcp`, remove per-row FTS delete in `RebuildAll`, add `UpsertStateFile`, and reach ≥ 80% coverage in `zarah/internal/index`.
- [ ] 015.7 Harden `spool` and raise coverage — validate UUIDv7 in `Ack`/`Reject`, ignore `os.ErrNotExist` in `List`, and reach ≥ 80% coverage in `zarah/internal/spool`.
- [ ] 015.8 Harden `syncclient` and add `sync --global` — validate response `event_id` against sent chunk, enforce cross-repo `repo_id` checks on pull, lock `sync-state.yaml` with `flock`, abort stalled `has_more` loops, use RFC3339 `time.Time` LWW in `SyncHandoff`, add `zarah sync --global` + post-pull index refresh, and wire best-effort `_global`/handoff sync into hooks.
- [ ] 015.9 Harden `server` and `gitrepo` — add HTTP timeouts and `MaxHeaderBytes`, SHA-256 constant-time auth comparison, RFC3339 handoff validation/LWW, `413` + trailing-JSON rejection in `/v1/search`, targeted per-repo index updates in `reconciler`, `CommitWorker.Flush` retry-on-failure, and atomic `.gitignore` write.
- [ ] 015.10 Harden `web` console — restrict traversal check to path only (allowing `?q=v1..v2`), render handoff-only projects (`200`), buffer `renderPage` and pass real `*http.Request` to `http.NotFound`, switch login to `PostFormValue`, set `Secure` cookie under TLS/proxy, hash-compare token, and add per-IP login rate limiting (`429`).
- [ ] 015.11 Harden `plugins`, `bootstrap`, and `handoff` — preserve file modes (`0600`) and quote `binPath` in hooks while dropping unused `antigravityManifest`; tighten `bootstrap` secret regexes (`sk-` word boundary + modern tokens) and resolve symlinks before `IsSensitiveFile`; add UTF-8-safe `FromAgent` truncation, header sanitization, and secret filtering in `handoff`.
- [ ] 015.12 Align specs `000`, `002`, `007`–`014` — update specs with concise notes reflecting `zarah-server` `.deb`, monotonic versioning, `bootstrap` spool wiring, `handoff` no-empty-dir fast-path, `SyncHooks.OnAppend`, `plugin` flags, and `015` hardening contracts.
- [ ] 015.13 Fix existing docs (EN + PT-BR) — fix `zarah search`, `zarah plugin export --tool`, `--scope workspace`, Claude Code / Antigravity / Cursor / Gemini / Codex manual snippets, hardened `systemd` unit, and document `zarah-server` `.deb` and `zarah sync --global` across `README*.md`, `docs/architecture*.md`, and `docs/mcp-and-hooks*.md`.
- [ ] 015.14 Write bilingual user guide — create `docs/user-guide.md` and `docs/user-guide-PT.md` covering daily memory workflow, step-by-step multi-machine setup, and operations/maintenance with empty heading diff, linked from `README.md` and `README-PT.md`.
