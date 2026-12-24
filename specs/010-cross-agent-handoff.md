# 010 — Cross-agent handoff

- Status: `done`
- Depends on: `004, 006, 007, 008`

## Goal

Capture, locally consume, and automatically inject bounded cross-agent session handoffs (`handoff.md`) — including the 4th MCP tool `memory_handoff` and updated plugin templates — so developers can switch seamlessly between Antigravity, Claude Code, Codex, Gemini CLI, and Cursor without losing active task context.

## Invariants

From [000-constitution.md](000-constitution.md):

- Single-slot file at `<data-dir>/projects/<repo-id>/handoff.md`, hard-bounded to `≤ 400` tokens (`1600` UTF-8 bytes rendered via `(len + 3) / 4`).
- Strict privacy boundary: records only branch name, up to `15` modified file paths from `git status --porcelain` (never diffs, file contents, or raw transcripts), plus short `summary` and `next_step` strings (`≤ 512` bytes each).
- All reads/writes execute under `store.WithLock(repoID, ...)` using atomic file replacement (`tmp` → `fsync` → `close` → `rename`).
- Default TTL is `72` hours (configurable `1..720` hours). Expired or already-consumed handoffs are never injected.
- Consume-once semantics on `session-start` prevent stale handoffs from looping across subsequent sessions.
- Read-only / missing fast-path: `Load`, `Consume`, and `Clear` check `os.Stat(Path(store, repoID))` before acquiring `store.WithLock`, returning immediately without creating empty `projects/<repo-id>/` directories or `.lock` files when `handoff.md` is absent.
- Hardening: `FromAgent` is truncated on valid UTF-8 rune boundaries (max 64 bytes); `FormatContextBlock` sanitizes `\r`, `\n`, and `-->` from header metadata; secret patterns in `Summary` / `NextStep` are rejected on `Capture` and skipped when falling back to `state.md`.

## Behavior

### `handoff.md` format

```markdown
---
schema_version: 1
repo_id: zarah-3a9f12c04e8b
from_agent: claude-code
created_at: "2026-12-24T10:15:00Z"
expires_at: "2026-12-27T10:15:00Z"
branch: feat/auth-refresh
dirty_files_count: 2
consumed: false
---

## Current Task

Refactoring session cookie signing to HMAC-SHA256.

## Modified Files

- zarah/internal/server/auth.go
- zarah/internal/server/auth_test.go

## Next Immediate Action

Fix the failing expiry test in TestCookieExpiry.
```

### Go package (`zarah/internal/handoff/`)

```go
package handoff

const (
	MaxTokens       = 400
	MaxModifiedList = 15
	DefaultTTLHrs   = 72
)

type HandoffDoc struct {
	SchemaVersion   int      `yaml:"schema_version" json:"schema_version"`
	RepoID          string   `yaml:"repo_id" json:"repo_id"`
	FromAgent       string   `yaml:"from_agent" json:"from_agent"`
	CreatedAt       string   `yaml:"created_at" json:"created_at"` // RFC3339 UTC
	ExpiresAt       string   `yaml:"expires_at" json:"expires_at"` // RFC3339 UTC
	Branch          string   `yaml:"branch,omitempty" json:"branch,omitempty"`
	DirtyFilesCount int      `yaml:"dirty_files_count" json:"dirty_files_count"`
	Consumed        bool     `yaml:"consumed" json:"consumed"`
	Summary         string   `yaml:"-" json:"summary"`
	ModifiedFiles   []string `yaml:"-" json:"modified_files,omitempty"`
	NextStep        string   `yaml:"-" json:"next_step"`
}

type CaptureOptions struct {
	DataDir   string
	RepoID    string
	RootDir   string // optional; used to query git branch and modified file paths only
	FromAgent string
	Summary   string // optional; defaults to latest [WIP] item in state.md
	NextStep  string // optional; defaults to latest [NEXT] item in state.md
	TTLHours  int    // default 72, range 1..720
	Now       time.Time
}

func Render(doc HandoffDoc) ([]byte, error)
func Parse(data []byte) (HandoffDoc, error)
func FormatContextBlock(doc HandoffDoc) string
func Capture(store *memory.Store, opts CaptureOptions) (HandoffDoc, error)
func Load(store *memory.Store, repoID string) (HandoffDoc, bool, error)
func Consume(store *memory.Store, repoID string, now time.Time) (HandoffDoc, bool, error)
func Clear(store *memory.Store, repoID string) error
```

#### Token-ceiling truncation (`Render`)

If rendered bytes exceed `1600` (`400` tokens):
1. Drop trailing entries from `ModifiedFiles` one by one until `<= 1600` bytes.
2. If still over budget, truncate `Summary` at a UTF-8 rune boundary with `...`.
3. If still over budget, truncate `NextStep` at a UTF-8 rune boundary with `...`.

#### Context injection block (`FormatContextBlock`)

```markdown
<!-- zarah:handoff from=<from_agent> branch=<branch> created=<created_at> -->
<raw handoff.md content>
<!-- /zarah:handoff -->
```

#### Consume-once logic (`Consume`)

1. Acquire `store.WithLock(repoID, ...)`.
2. Load `projects/<repo-id>/handoff.md`; if absent, `consumed == true`, or `now.After(expiresAt)`, return `HandoffDoc{}, false, nil`.
3. Set `doc.Consumed = true` and write atomically back to `handoff.md`.
4. Return `doc, true, nil`.

### 4th MCP tool (`memory_handoff`)

Registered on `mcp.Server` via `RegisterTool` from `006`:

`inputSchema`:

```json
{
  "type": "object",
  "additionalProperties": false,
  "required": ["action"],
  "properties": {
    "action": { "type": "string", "enum": ["write", "read", "clear"] },
    "summary": { "type": "string", "maxLength": 512 },
    "next_step": { "type": "string", "maxLength": 512 },
    "from_agent": { "type": "string", "maxLength": 64 },
    "ttl_hours": { "type": "integer", "minimum": 1, "maximum": 720, "default": 72 },
    "project_path": { "type": "string" },
    "repo_id": { "type": "string" }
  }
}
```

- `write`: calls `Capture` and returns JSON of `HandoffDoc`.
- `read`: calls `Load` (non-destructive) and returns `{"exists": bool, "handoff": HandoffDoc|null}`.
- `clear`: calls `Clear` and returns `{"cleared": true}`.

### Lifecycle hook wiring (`007`)

- `hooks.HandoffHooks.CaptureHandoff`: called at `session-end`. Refreshes `handoff.md` only when the project has at least one active `[WIP]`/`[NEXT]` item or dirty Git file paths (avoids creating noisy empty handoffs).
- `hooks.HandoffHooks.ConsumeHandoff`: called at `session-start`. Calls `Consume` and returns `FormatContextBlock(doc)` when available.

### Plugin template update (`008`)

Update `zarah/internal/plugins/templates.go` so the bundled `rules/AGENTS.md`, `skills/zarah-memory/SKILL.md`, `GEMINI.md`, Codex `AGENTS.md` block, and Cursor `zarah-memory.mdc` document `memory_handoff` alongside `memory_get_state`, `memory_append`, and `memory_search`.

### CLI commands (`zarah handoff`)

```text
zarah handoff write [--project <dir>] [--repo-id <id>] [--agent <name>] [--summary <text>] [--next <text>] [--ttl-hours <N>] [--json]
zarah handoff show [--project <dir>] [--repo-id <id>] [--json]
zarah handoff clear [--project <dir>] [--repo-id <id>]
```

- Exit codes: `0` success, `1` I/O/Git error, `2` invalid flags or validation error.

## Acceptance

- `zarah/internal/handoff/handoff_test.go`:
  - `TestHandoffRoundTripAnd400TokenCeiling` (verifies truncation order: file list → summary → next step).
  - `TestConsumeOnceAndTTLExpiry` (first `Consume` returns `true`, second returns `false`, expired returns `false`).
  - `TestCaptureReadsOnlyPathsNeverDiffs` (dirty repo with secret content inside a modified file; verifies file path appears and secret file content never appears).
  - `TestMCPMemoryHandoffTool` (`write`, `read`, `clear` via `mcp.Server.RegisterTool`).
  - `TestHookSessionEndToSessionStartHandoff` (end-to-end switch from `claude-code` to `codex`).
  - `TestPluginTemplatesIncludeMemoryHandoff`.
- Human-runnable checkpoint:
  - `make build` then run `./target/debug/zarah handoff write --repo-id demo-000000000001 --agent claude-code --summary "Investigating auth bug" --next "Check cookie TTL"`.
  - Create a temp directory with `.zarah-id` set to `demo-000000000001` and run `./target/debug/zarah hook session-start --project "$TMP"` twice: first call prints `<!-- zarah:handoff ... -->`, second call omits it (consumed).

## Out of scope

- Remote handoff HTTP sync client (`011`) and server endpoints `GET`/`PUT /v1/projects/{repoID}/handoff` (`012`).
- Embedded read-only Web console (`013`).
- Full bilingual documentation (`014`).

## Tasks

Check a box only in the change that implements that task. One change implements one task and stops. Set this spec to `done` in [INDEX.md](INDEX.md) only when every box is checked. Prefer one git commit per task. Keep each task atomic — do not join independent deliverables with "and".

- [x] 010.1 Implement `handoff.md` codec and local lifecycle — add `zarah/internal/handoff/handoff.go` (`Render`, `Parse`, `Capture`, `Load`, `Consume`, `Clear`, 400-token truncation, path-only Git status) and unit tests; verify tests pass.
- [x] 010.2 Register `memory_handoff` MCP tool — add `zarah/internal/handoff/mcp.go` registering the 4th tool via `mcp.Server.RegisterTool` with `TestMCPMemoryHandoffTool`; verify tests pass.
- [x] 010.3 Wire handoff callbacks into lifecycle hooks — connect `hooks.HandoffHooks` to `handoff.Capture` and `handoff.Consume` with `TestHookSessionEndToSessionStartHandoff`; verify tests pass.
- [x] 010.4 Update plugin templates with `memory_handoff` — update `zarah/internal/plugins/templates.go` and add `TestPluginTemplatesIncludeMemoryHandoff`; verify `go test -v ./zarah/internal/plugins/...` passes.
- [x] 010.5 Wire `zarah handoff` CLI commands — register `write`, `show`, and `clear` subcommands in `zarah/internal/cli/` with CLI checkpoint test; verify consume-once checkpoint passes.
