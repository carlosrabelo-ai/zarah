# 010 — Cross-agent handoff

- Status: `done`
- Depends on: `002, 006, 007, 008, 009`

## Goal

Provide a bounded, single-slot cross-agent session handoff (`handoff.md`, ≤ 400 tokens, default TTL `72h`) exposed via `zarah handoff <write|show|clear>`, the `memory_handoff` MCP tool, and consume-once lifecycle hook callbacks.

## Invariants

From [000-constitution.md](000-constitution.md):

- Hard ceiling: `400` tokens (`1600` UTF-8 bytes max) using `(len(utf8_bytes) + 3) / 4`.
- `SchemaVersion = 1`; default TTL is `72h` (valid range `1..720` hours).
- `GitSnapshot` records only branch name and dirty file paths — never file contents or diffs.
- Summary and next-step text filter secrets via `bootstrap.ContainsSecret` and truncate on valid UTF-8 rune boundaries.
- `Load`, `Consume`, and `Clear` never create directories for missing repos.
- Header fields are sanitized before rendering context blocks.

## Behavior

### Document codec and operations (`zarah/internal/handoff/handoff.go`)

- `Path(store, repoID)` returns `projects/<repo-id>/handoff.md`.
- `HandoffDoc` holds YAML frontmatter (`schema_version`, `repo_id`, `from_agent`, `created_at`, `expires_at`, `consumed`, `branch`, `dirty_files`, `total_dirty`) plus bounded `summary` and `next_step` sections (max 512 bytes each).
- `Render`, `Parse`, `WriteAtomic`, `Load`, `LoadUnlocked`, `Capture`, `Consume` (marks consumed atomically on read; respects TTL expiry), and `Clear`.
- `FormatContextBlock(doc HandoffDoc) string` renders a sanitized bounded block for `session-start` injection.
- `GitSnapshot(rootDir string) (branch string, files []string, totalDirty int)`.

### Hook and MCP integration (`hooks.go`, `mcp.go`)

- `NewHookCallbacks(dataDir string, store *memory.Store, now func() time.Time) hooks.HandoffHooks`: consumes active handoff on `session-start` and captures lightweight snapshot on `session-end`.
- `session-start` pushes the consumed handoff to the sync server when sync is enabled; `handoff clear` and `memory_handoff clear` also overwrite the remote slot with a consumed, expired tombstone so cleared handoffs are not pulled back.
- `RegisterMCPTool(srv *mcp.Server, opts MCPOptions)`: registers `memory_handoff` (`action`: `write|read|clear`) enforcing `DisallowUnknownFields()`.

### CLI (`zarah/internal/cli/cmd_handoff.go`)

- `zarah handoff write [--project <dir>] [--repo-id <id>] [--agent <name>] [--summary <text>] [--next <text>] [--ttl-hours <1..720>] [--json]`
- `zarah handoff show [--project <dir>] [--repo-id <id>] [--json]`
- `zarah handoff clear [--project <dir>] [--repo-id <id>]`

## Acceptance

- `zarah/internal/handoff/handoff_test.go`: `TestHandoffRoundTripAnd400TokenCeiling`, `TestConsumeOnceAndTTLExpiry`, `TestCaptureReadsOnlyPathsNeverDiffs`, `TestMCPMemoryHandoffTool`, `TestHookSessionEndToSessionStartHandoff`, `TestSessionStartPushesConsumedHandoff`, `TestLoadConsumeClearMissingRepoCreatesNoDirectory`, `TestFromAgentUTF8SafeTruncation`, `TestFormatContextBlockSanitizesHeader`, `TestCaptureFiltersSecrets`.
- `zarah/internal/cli/cmd_handoff_test.go`: `TestHandoffCommandsAndConsumeOnce`, `TestHandoffClearPushesRemoteTombstone`.
- Checkpoint: run `zarah handoff write --summary "test" --next "verify"`, inspect with `zarah handoff show`, and remove with `zarah handoff clear`.

## Out of scope

- Syncing `handoff.md` over HTTP/REST (`011`, `012`).
- Displaying active handoffs in the Web console (`013`).

## Tasks

- [x] 010.1 Implement handoff document codec and store ops — add `zarah/internal/handoff/handoff.go` with 400-token cap, TTL, `GitSnapshot`, UTF-8-safe truncation, and secret filtering.
- [x] 010.2 Implement hook and MCP handoff adapters — add `hooks.go` (`NewHookCallbacks`) and `mcp.go` (`RegisterMCPTool`) plus `handoff_test.go`.
- [x] 010.3 Wire `zarah handoff` CLI subcommands — add `zarah/internal/cli/cmd_handoff.go` and `cmd_handoff_test.go`.
