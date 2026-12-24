# 007 — Lifecycle hooks

- Status: `done`
- Depends on: `004, 005`

## Goal

Provide non-blocking `zarah hook session-start` and `zarah hook session-end` commands that inject bounded `state.md` context at session startup and flush explicit distilled events, compact state, and refresh FTS5 at session end while enforcing the local privacy boundary.

## Invariants

From [000-constitution.md](000-constitution.md):

- Hooks never read, store, or transmit raw conversation transcripts (`transcript`, `transcript_path`, `transcriptPath`, `messages`, `prompt`, `lastUserInput`, `tool_output`, `artifactDirectoryPath`, or any unrecognized fields).
- Hooks never block agent startup or exit: offline states, uninitialized projects, or optional sync failures log a warning to `stderr` and return exit code `0`.
- Exit code `2` is returned only for invalid CLI flags or malformed hook subcommand names.
- All injected context comes solely from compacted `state.md` (bounded by `TokenBudget`, default `1500` tokens).

## Behavior

### Go package (`zarah/internal/hooks/hooks.go`)

```go
package hooks

type DistilledEventInput struct {
	Type    memory.EventType `json:"type"`
	Content string           `json:"content"`
	Tags    []string         `json:"tags,omitempty"`
}

// HookInput tolerates extra fields emitted by Antigravity, Claude Code, Codex,
// Gemini CLI, and Cursor while strictly ignoring raw conversation/transcript fields.
type HookInput struct {
	CWD            string                `json:"cwd"`
	WorkspacePaths []string              `json:"workspacePaths,omitempty"`
	SessionID      string                `json:"session_id"`     // local diagnostic only, never persisted/synced
	ConversationID string                `json:"conversationId"` // Antigravity local diagnostic only, never persisted/synced
	Events         []DistilledEventInput `json:"events,omitempty"`
}

type SyncHooks struct {
	PullState  func(ctx context.Context, repoID string) error
	OnAppend   func(ev memory.Event, remoteURL string) error
	DrainSpool func(ctx context.Context) (synced int, pending int, err error)
	Timeout    time.Duration // default 1500ms
}

type HandoffHooks struct {
	ConsumeHandoff func(ctx context.Context, repoID string) (contextBlock string, err error)
	CaptureHandoff func(ctx context.Context, repoID, dir, agent string) error
}

type Options struct {
	DataDir       string
	MachineID     string
	IncludeGlobal bool // default true
	Store         *memory.Store
	Index         *index.Index
	Sync          SyncHooks
	Handoff       HandoffHooks
	Stderr        io.Writer
	Now           func() time.Time
}

type StartOutput struct {
	RepoID            string `json:"repo_id"`
	Exists            bool   `json:"exists"`
	Revision          uint64 `json:"revision"`
	TokenEstimate     int    `json:"token_estimate"`
	AdditionalContext string `json:"additionalContext"`
}

type EndOutput struct {
	RepoID        string `json:"repo_id"`
	Appended      int    `json:"appended"`
	Deduplicated  int    `json:"deduplicated"`
	Compacted     bool   `json:"compacted"`
	Evicted       int    `json:"evicted"`
	TokenEstimate int    `json:"token_estimate"`
	Synced        int    `json:"synced"`
	SpoolPending  int    `json:"spool_pending"`
}

func ParseHookInput(r io.Reader) (HookInput, error)
func SessionStart(ctx context.Context, opts Options, projectOverride string, stdin io.Reader) (StartOutput, error)
func SessionEnd(ctx context.Context, opts Options, projectOverride string, stdin io.Reader) (EndOutput, error)
```

### Privacy filter (`ParseHookInput`)

- Empty stdin or whitespace-only stdin returns zero `HookInput{}` and `nil` error.
- Reads up to `1048576` bytes (1 MiB) from `stdin`.
- Decodes JSON into a struct containing ONLY `cwd`, `workspacePaths`, `session_id`, `conversationId`, and `events` (explicitly omitting `DisallowUnknownFields` so agent payloads carrying `transcript_path`, `transcriptPath`, `transcript`, `messages`, `lastUserInput`, `artifactDirectoryPath`, `hook_event_name`, or `tool_input` are accepted and silently discarded).
- Never opens or stats `transcript_path` or `transcriptPath`.
- Never copies `session_id` or `conversationId` into `state.md`, `log/*.md`, or `SpoolEvent`.
- Malformed non-empty JSON does not abort the hook: `SessionStart`/`SessionEnd` log `zarah hook: ignoring malformed stdin JSON: <err>\n` to `stderr` and proceed using `projectOverride` / `os.Getwd()`.

### `zarah hook session-start`

```text
zarah hook session-start [--project <dir>] [--no-global] [--format <text|json|claude|antigravity>]
```

1. Resolve target directory: `--project` flag → `HookInput.CWD` → `HookInput.WorkspacePaths[0]` (if non-empty) → `os.Getwd()`.
2. Resolve `repo_id` via `projectid.Resolve(dir, opts.DataDir)`.
3. If `opts.Sync.PullState != nil`, call it with `context.WithTimeout(ctx, opts.Sync.Timeout)`. Any error is written as `zarah hook: remote pull skipped: <err>\n` to `stderr` and ignored.
4. Load `projects/<repo-id>/state.md` (and `projects/_global/state.md` when `opts.IncludeGlobal && !noGlobal`).
5. Assemble context block in order:
   - If `_global/state.md` exists: prepend `<!-- zarah:global rev=<N> tokens=<T> -->\n<raw global state.md>\n<!-- /zarah:global -->\n`.
   - If project `state.md` exists: append `<!-- zarah:memory repo=<repo-id> rev=<N> tokens=<T> -->\n<raw state.md contents>\n<!-- /zarah:memory -->`.
   - If `opts.Handoff.ConsumeHandoff != nil`, invoke it best-effort (errors logged to `stderr`) and append the returned `<!-- zarah:handoff ... -->` block when non-empty.
6. Output:
   - `--format text` (default): prints the assembled block if non-empty, else prints nothing.
   - `--format json`: prints JSON encoding of `StartOutput` (`exists` is `true` when project state, global state, or handoff block is present).
   - `--format claude`: prints `{"hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":"<assembled block>"}}` when non-empty, else `{}` (compatible with Claude Code and Gemini CLI).
   - `--format antigravity`: prints strict protojson `{"injectSteps":[{"systemMessage":{"systemMessage":"<assembled block>"}}]}` when non-empty, else `{}` (zero unrecognized keys).
7. Returns exit code `0`.

### `zarah hook session-end`

```text
zarah hook session-end [--project <dir>] [--format <text|json|claude|antigravity>]
```

1. Resolve target directory and `repo_id` identically to `session-start`.
2. For each entry in `HookInput.Events` (if any):
   - Call `opts.Store.Append(...)` with `MachineID: opts.MachineID`.
   - Invalid entries are skipped with a warning to `stderr` (`zarah hook: skipped event: <err>\n`).
   - Count `Appended` vs `Deduplicated`; upsert non-deduplicated events into `opts.Index`.
3. Call `opts.Store.CompactProject(repoID, now)` to expire stale `[WIP]` / `[FAILED]` items and enforce the 1,500-token ceiling. Record `Compacted`, `Evicted`, `TokenEstimate`.
4. Call `opts.Index.SyncIncremental(ctx)` (auto-rebuild if `NeedsRebuild()`). Errors are logged to `stderr` and do not fail the hook.
5. If `opts.Handoff.CaptureHandoff != nil`, invoke it best-effort (errors logged to `stderr`) to refresh `projects/<repo-id>/handoff.md`. The CLI derives the `agent` hint from `--format` (`"claude"` or `"antigravity"`; `""` for `text`/`json`).
6. If `opts.Sync.DrainSpool != nil`, call it with `context.WithTimeout(ctx, opts.Sync.Timeout)`. Errors are logged to `stderr` and leave pending spool files intact.
7. Output:
   - `--format text` (default): prints `zarah hook session-end: repo=<id> appended=<A> dedup=<D> evicted=<E> tokens=<T> synced=<S> pending=<P>\n`.
   - `--format json`: prints JSON encoding of `EndOutput`.
   - `--format claude`: prints `{}` (compatible with Claude Code `Stop` and Gemini CLI `SessionEnd`).
   - `--format antigravity`: prints `{"decision":"allow"}` (compatible with Antigravity `Stop` hook strict protojson).
8. Returns exit code `0`.

### Unknown hook event

`zarah hook <other>` prints `zarah: unknown hook "<other>" (expected session-start or session-end)\n` to `stderr` and exits `2`.

## Acceptance

- `zarah/internal/hooks/hooks_test.go`:
  - `TestPrivacyBoundaryDiscardsTranscriptFields` (feeds JSON containing `transcript_path` pointing to a sentinel file and raw `transcript` text; asserts file is never opened and raw text never appears in `log/`, `state.md`, or `index.db`).
  - `TestCamelCaseTranscriptPathIgnored` (verifies Antigravity payloads with `workspacePaths`, `conversationId`, `transcriptPath`, `lastUserInput`, and `artifactDirectoryPath` resolve workspace properly and never open or persist sensitive fields).
  - `TestSessionStartEmptyAndUninitializedReturnsZero`.
  - `TestSessionStartTextAndJSONFormats` (verifies `<!-- zarah:memory ... -->` wrapper and `additionalContext` JSON key).
  - `TestSessionStartInjectsGlobalAndHandoffBlocks` (verifies `_global` prepended, project state middle, handoff appended, and `--no-global` suppresses `_global`).
  - `TestAntigravityAndClaudeHookFormats` (verifies exact strict JSON keys for `--format claude` and `--format antigravity` on both `session-start` and `session-end`).
  - `TestSessionStartToleratesPullFailure`.
  - `TestSessionEndFlushesCompactsAndReindexes` (verifies expired `[WIP]` eviction and FTS5 sync).
  - `TestSessionEndToleratesDrainFailureAndMalformedStdin`.
- Human-runnable checkpoint:
  - `make build`, pipe `{"cwd":"<temp>","transcript":"SECRET_SHOULD_NOT_LEAK","events":[{"type":"NEXT","content":"Wire spool drain"}]}` into `./target/debug/zarah hook session-end --format json`, then run `./target/debug/zarah hook session-start --project <temp> --format text` and verify `Wire spool drain` is printed and `SECRET_SHOULD_NOT_LEAK` is absent.

## Out of scope

- Agent plugin bundles and tool installers (`008`).
- Cross-agent `handoff.md` implementation wired into `HandoffHooks` (`010`).
- Wiring `SyncHooks.PullState` and `SyncHooks.DrainSpool` to the offline spool and HTTP/REST sync client (`011`).
- Central sync daemon (`012`).
- Agent-specific documentation and manual configuration examples (`014`).

## Tasks

Check a box only in the change that implements that task. One change implements one task and stops. Set this spec to `done` in [INDEX.md](INDEX.md) only when every box is checked. Prefer one git commit per task. Keep each task atomic — do not join independent deliverables with "and".

- [x] 007.1 Implement hook input parser and privacy boundary — add `zarah/internal/hooks/input.go` and privacy tests ensuring `transcript`/`transcript_path` are ignored and never read; verify tests pass.
- [x] 007.2 Implement `session-start` handler and output formatters — add `session-start` logic and `text`/`json`/`claude`/`antigravity` formatters in `zarah/internal/hooks/hooks.go` with tests; verify `go test -v ./zarah/internal/hooks/...` passes.
- [x] 007.3 Implement `session-end` handler — add `session-end` explicit distilled event flush, compaction, incremental reindex, and non-blocking drain logic with `hooks_test.go`; verify `go test -v ./zarah/internal/hooks/...` passes.
- [x] 007.4 Wire `zarah hook` CLI commands — register `zarah hook session-start` and `zarah hook session-end` (with `--project`, `--format`) in `zarah/internal/cli/`; verify exit code `2` on unknown hook names and run the end-to-end privacy checkpoint.
