# 007 — Lifecycle hooks

- Status: `done`
- Depends on: `002, 005`

## Goal

Provide synchronous `zarah hook session-start` and `zarah hook session-end` handlers that inject bounded project/global/handoff context, flush explicit distilled events, enforce strict privacy boundaries, and emit agent-compatible output formats.

## Invariants

From [000-constitution.md](000-constitution.md):

- Raw transcripts, `transcript_path` / `transcriptPath`, prompt histories, tool outputs, and unknown JSON fields are discarded unconditionally and never opened or persisted.
- Inbound hook stdin is capped at `MaxHookInputBytes = 1048576` (1 MiB).
- Hooks never block coding agents: `DefaultSyncTimeout = 1500ms`; offline, empty, uninitialized, or sync-error states still return exit code `0`.
- Optional callback structs (`HandoffHooks`, `SyncHooks`) keep `hooks` decoupled from `handoff` (`010`) and `syncclient` (`011`).

## Behavior

### Input parsing and privacy filter (`zarah/internal/hooks/input.go`)

- `ParseHookInput(r io.Reader) (HookInput, error)`: handles empty/whitespace stdin gracefully, supports both snake_case and Antigravity camelCase payloads, explicitly ignores `transcript_path`, `transcriptPath`, and extra fields, and rejects malformed or > 1 MiB payloads.
- Accepts explicit distilled events only (`DistilledEventInput`) plus optional agent/cwd metadata.

### Output formatting (`zarah/internal/hooks/format.go`)

- `FormatStartOutput(format string, out StartOutput) (string, error)` and `FormatEndOutput(format string, out EndOutput) (string, error)`.
- Supports `text`, `json`, `claude`, and `antigravity` formats (producing strict protojson-compatible fields expected by Antigravity hooks).

### Handlers (`zarah/internal/hooks/hooks.go`, `session_end.go`)

- `SessionStart(ctx context.Context, opts Options, projectOverride string, stdin io.Reader) (StartOutput, error)`:
  - Resolves project scope, invokes optional `SyncHooks` pull within `DefaultSyncTimeout` (tolerating failures).
  - Loads project `state.md`, optional `_global/state.md`, and optional active handoff via `HandoffHooks`.
  - Returns empty output with exit `0` when uninitialized.
- `SessionEnd(ctx context.Context, opts Options, projectOverride string, stdin io.Reader) (EndOutput, error)`:
  - Flushes explicit distilled events from stdin (ignoring malformed stdin gracefully), compacts `state.md`, updates `index.db`, invokes optional `HandoffHooks` capture, and drains spool via optional `SyncHooks` (tolerating failures).

### CLI (`zarah/internal/cli/cmd_hook.go`)

- `zarah hook session-start [--project <dir>] [--repo-id <id>] [--format <text|json|claude|antigravity>] [--no-sync]`
- `zarah hook session-end [--project <dir>] [--repo-id <id>] [--format <text|json|claude|antigravity>] [--no-sync]`

## Acceptance

- `zarah/internal/hooks/input_test.go`: `TestParseHookInputEmptyAndWhitespace`, `TestParseHookInputIgnoresTranscriptAndExtraFields`, `TestParseHookInputAntigravityCamelCasePayload`, `TestParseHookInputMalformedAndOversize`.
- `zarah/internal/hooks/hooks_test.go`: `TestSessionStartEmptyAndUninitializedReturnsZero`, `TestSessionStartTextAndJSONFormats`, `TestSessionStartInjectsGlobalAndHandoffBlocks`, `TestAntigravityAndClaudeHookFormats`, `TestSessionStartToleratesPullFailure`, `TestCamelCaseTranscriptPathIgnored`, `TestPrivacyBoundaryDiscardsTranscriptFields`, `TestSessionEndFlushesCompactsAndReindexes`, `TestSessionEndToleratesDrainFailureAndMalformedStdin`.
- `zarah/internal/cli/cmd_hook_test.go`: `TestHookCommandsEndToEnd`, `TestHookCommandErrors`, `TestHookPropagatesVersionAndAgentHint`.
- Checkpoint: pipe `{}` into `./target/debug/zarah hook session-start --format json` and confirm exit code `0` with valid JSON output.

## Out of scope

- Agent plugin installers (`008`).
- Cross-agent handoff storage callbacks (`010`).
- Sync pull/drain callbacks (`011`).

## Tasks

- [x] 007.1 Implement privacy-bounded hook input parser — add `zarah/internal/hooks/input.go` and `input_test.go` discarding transcript fields and capping input at 1 MiB.
- [x] 007.2 Implement hook output formatters — add `zarah/internal/hooks/format.go` supporting `text`, `json`, `claude`, and `antigravity` formats.
- [x] 007.3 Implement `SessionStart` and `SessionEnd` handlers — add `hooks.go`, `session_end.go`, and `hooks_test.go` with optional `HandoffHooks`/`SyncHooks` and fault tolerance.
- [x] 007.4 Wire `zarah hook` CLI subcommand — add `zarah/internal/cli/cmd_hook.go` and `cmd_hook_test.go`.
