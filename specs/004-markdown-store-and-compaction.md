# 004 — Markdown store and compaction

- Status: `implementing`
- Depends on: `003`

## Goal

Implement the file-first Markdown storage layer (`state.md` and append-only `log/YYYY-MM-DD.md`), deterministic deduplication, hard 1,500-token compaction with FIFO expiration, advisory file locking, and CLI commands `zarah state` and `zarah append`.

## Invariants

From [000-constitution.md](000-constitution.md):

- Markdown files under `<data-dir>/projects/<repo-id>/` are the sole source of truth.
- `state.md` after compaction never exceeds `TokenBudget` (default `1500` tokens using `(len(utf8_bytes) + 3) / 4`, i.e., `6000` bytes max).
- Evicted items from `state.md` are never deleted from `log/YYYY-MM-DD.md`.
- Every read-modify-write acquires an exclusive advisory `syscall.Flock` on `projects/<repo-id>/.lock`.
- `state.md` is always written atomically (`tmp` → `fsync` → `close` → `rename` → parent dir `fsync`).
- `Reduce()` is pure and deterministic: given the same set of events in any arrival order, it produces a bit-for-bit identical `StateDoc`.
- Content length is capped at `1024` UTF-8 bytes; tags are capped at `8` entries matching `^[a-z0-9][a-z0-9._-]{0,31}$`.

## Behavior

### On-disk layout

```text
<data-dir>/
└── projects/
    └── <repo-id>/
        ├── .lock
        ├── state.md
        └── log/
            └── YYYY-MM-DD.md
```

### Go types (`zarah/internal/memory/types.go`)

```go
package memory

type EventType string

const (
	EventDecision EventType = "DECISION"
	EventWIP      EventType = "WIP"
	EventNext     EventType = "NEXT"
	EventDeadEnd  EventType = "DEAD_END"
)

type Event struct {
	ID          uuidv7.ID `json:"event_id"`
	RepoID      string    `json:"repo_id"`
	Type        EventType `json:"type"`
	Content     string    `json:"content"`
	Tags        []string  `json:"tags,omitempty"`
	Timestamp   time.Time `json:"timestamp"`
	MachineID   string    `json:"machine_id"`
	ContentHash string    `json:"content_hash"`
	Supersedes  string    `json:"supersedes,omitempty"`
}

type StateCounts struct {
	Decisions int `yaml:"decisions" json:"decisions"`
	WIP       int `yaml:"wip" json:"wip"`
	Next      int `yaml:"next" json:"next"`
	DeadEnds  int `yaml:"dead_ends" json:"dead_ends"`
}

type StateFrontmatter struct {
	SchemaVersion int         `yaml:"schema_version" json:"schema_version"`
	RepoID        string      `yaml:"repo_id" json:"repo_id"`
	RemoteURL     string      `yaml:"remote_url,omitempty" json:"remote_url,omitempty"`
	UpdatedAt     string      `yaml:"updated_at" json:"updated_at"`
	Revision      uint64      `yaml:"revision" json:"revision"`
	TokenEstimate int         `yaml:"token_estimate" json:"token_estimate"`
	TokenBudget   int         `yaml:"token_budget" json:"token_budget"`
	Counts        StateCounts `yaml:"counts" json:"counts"`
}

type StateItem struct {
	ID          string
	Timestamp   string // RFC3339 UTC
	Type        EventType
	Content     string // single-line normalized for state.md rendering
	Tags        []string
	ContentHash string
	LastSeen    string // RFC3339 UTC
}

type StateDoc struct {
	Frontmatter    StateFrontmatter
	Decisions      []StateItem
	CurrentAndNext []StateItem
	DeadEnds       []StateItem
}

type CompactionConfig struct {
	TokenBudget       int // default 1500 (used for project repos)
	GlobalTokenBudget int // default 500 (used when repoID == "_global")
	WIPTTLDays        int // default 14
	DeadEndTTLDays int // default 90
	MaxWIP         int // default 10
	MaxNext        int // default 10
	MaxDeadEnds    int // default 15
	MaxDecisions   int // default 25
}

type CompactionReport struct {
	Compacted     bool
	EvictedCount  int
	EvictedIDs    []string
	TokenEstimate int
}

type AppendRequest struct {
	RepoID     string
	RemoteURL  string
	Type       EventType
	Content    string
	Tags       []string
	Supersedes string
	MachineID  string
	Force      bool // when true, write even if deduplicated
	Now        time.Time
}

type AppendResult struct {
	Event        Event
	Deduplicated bool
	MatchedID    string
	Compaction   CompactionReport
	Revision     uint64
	LogPath      string
	StatePath    string
}
```

### Validation rules

- `Type` must be one of `DECISION`, `WIP`, `NEXT`, `DEAD_END`; else `invalid event type "<val>": expected DECISION, WIP, NEXT, or DEAD_END`.
- `Content` trimmed must be non-empty (`event content cannot be empty`) and ≤ `1024` UTF-8 bytes (`event content exceeds maximum length of 1024 bytes`).
- `Tags`: deduplicated, lowercased, sorted ascending, max `8` (`too many tags: maximum is 8`), each matching `^[a-z0-9][a-z0-9._-]{0,31}$` (`invalid tag "<tag>"`).
- `Supersedes`: if non-empty, must pass `uuidv7.Parse` (`invalid supersedes id "<val>"`).

### `state.md` exact format

```markdown
---
schema_version: 1
repo_id: zarah-3a9f12c04e8b
remote_url: github.com/carlosrabelo/zarah
updated_at: "2026-12-23T15:30:00Z"
revision: 4
token_estimate: 142
token_budget: 1500
counts:
  decisions: 1
  wip: 1
  next: 1
  dead_ends: 1
---

## Active Decisions

- [2026-12-23T15:30:00Z] [DECISION] (id:0194b8c2-7f1a-7000-8000-1a2b3c4d5e6f) Use modernc.org/sqlite for CGO_ENABLED=0 static builds. [tags:architecture,sqlite]

## Current State & Next Steps

- [2026-12-23T15:31:00Z] [WIP] (id:0194b8c3-1122-7000-8000-1a2b3c4d5e70) Implement MCP stdio transport framing. [tags:mcp]
- [2026-12-23T15:32:00Z] [NEXT] (id:0194b8c4-3344-7000-8000-1a2b3c4d5e71) Add session-start hook privacy tests. [tags:hooks]

## Dead Ends / Do Not Retry

- [2026-12-23T15:33:00Z] [FAILED] (id:0194b8c5-5566-7000-8000-1a2b3c4d5e72) CGo mattn/go-sqlite3 broke static cross-compilation. [tags:sqlite]
```

Formatting rules:

- Exact three H2 headings in fixed order: `## Active Decisions`, `## Current State & Next Steps`, `## Dead Ends / Do Not Retry`.
- Item line grammar: `- [<RFC3339-UTC>] [<TAG>] (id:<uuidv7>) <single-line-content>` with optional trailing ` [tags:<csv>]` when tags are non-empty.
- `<TAG>` mapping: `DECISION` → `DECISION`, `WIP` → `WIP`, `NEXT` → `NEXT`, `DEAD_END` → `FAILED`.
- Multiline content has newlines/tabs collapsed to single spaces in `state.md` (full multiline content is preserved in `log/YYYY-MM-DD.md`).
- When `ParseState` parses an item from `state.md`, `LastSeen` defaults to `Timestamp` and `ContentHash` is recomputed via `ComputeContentHash(Type, Content)`. Because `Canonicalize` collapses newlines and tabs into single spaces, `ComputeContentHash` of a multiline `log/` event is identical to `ComputeContentHash` of its single-line `state.md` representation.
- When a section has no items, render `_None._` on the line below the heading.
- Deterministic ordering within each section: sorted ascending by `(Timestamp, ID)`.

### `log/YYYY-MM-DD.md` append-only format

Created on first event for UTC date `YYYY-MM-DD`:

```markdown
# zarah-3a9f12c04e8b — Log 2026-12-23

<!-- zarah:event id=0194b8c2-7f1a-7000-8000-1a2b3c4d5e6f ts=2026-12-23T15:30:00Z type=DECISION machine=workstation-01 hash=9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08 tags=architecture,sqlite supersedes= -->
### [15:30:00Z] DECISION (0194b8c2)

Use modernc.org/sqlite for CGO_ENABLED=0 static builds.

---
```

- `ParseLogFile(data []byte, repoID string) ([]Event, error)` parses every `<!-- zarah:event ... -->` header and its body up to the next `\n---\n` delimiter, reconstructing exact `Event` structs for FTS5 rebuilds and `Reduce()`.

### Deterministic deduplication (`zarah/internal/memory/dedup.go`)

```go
func Canonicalize(text string) string
func ComputeContentHash(eventType EventType, text string) string
func Tokenize(text string) map[string]struct{}
func Jaccard(a, b map[string]struct{}) float64
```

- `Canonicalize`: lowercase, replace every run of Unicode whitespace with a single ASCII space, trim leading/trailing ASCII punctuation and whitespace.
- `ComputeContentHash`: lowercase hex SHA-256 of `string(eventType) + "\x00" + Canonicalize(text)`.
- `Tokenize`: split `Canonicalize(text)` on non-letter/non-digit Unicode runes; drop tokens shorter than 2 runes.
- `Jaccard`: `float64(|a ∩ b|) / float64(|a ∪ b|)` (`0.0` if both sets are empty).
- Duplicate check against active items of the **same `EventType`** in `state.md`:
  1. If `Supersedes != ""`, remove active item whose `ID == Supersedes` (if found) and skip dedup against that removed item.
  2. Else if an active item has `ContentHash == ev.ContentHash` (computed on `ev.Content` or, for stored items parsed from `state.md`, recomputed via `ComputeContentHash`), mark `Deduplicated: true`, update `LastSeen`, skip log append (unless `Force == true`).
  3. Else if an active item has `Jaccard(Tokenize(item.Content), Tokenize(ev.Content)) >= threshold` (default `0.85`), mark `Deduplicated: true`, update `LastSeen`, skip log append (unless `Force == true`).

### Deterministic compaction & FIFO expiration (`zarah/internal/memory/compact.go`)

```go
func EstimateTokens(rendered []byte) int // (len(rendered) + 3) / 4
func Compact(doc *StateDoc, now time.Time, cfg CompactionConfig) CompactionReport
```

Algorithm (strict order):

1. **TTL expiration**:
   - Remove `WIP` items with `item.Timestamp < now.AddDate(0, 0, -cfg.WIPTTLDays)`.
   - Remove `DEAD_END` items with `item.Timestamp < now.AddDate(0, 0, -cfg.DeadEndTTLDays)`.
2. **Per-type FIFO caps**:
   - Sort each group ascending by `(Timestamp, ID)`.
   - Drop oldest items while `len(WIP) > MaxWIP` (10), `len(NEXT) > MaxNext` (10), `len(DEAD_END) > MaxDeadEnds` (15), `len(DECISION) > MaxDecisions` (25).
3. **Hard token ceiling (`cfg.TokenBudget`, default 1500)**:
   - Update `Frontmatter.Counts` and render `state.md`.
   - While `EstimateTokens(rendered) > cfg.TokenBudget`, evict exactly one oldest item (lowest `(Timestamp, ID)`) in strict type priority order:
     1. Oldest `WIP`
     2. Oldest `NEXT`
     3. Oldest `DEAD_END`
     4. Oldest `DECISION`
   - Re-render and recompute `EstimateTokens` until `<= cfg.TokenBudget` or all sections are empty.
4. Set `Frontmatter.TokenEstimate = EstimateTokens(rendered)`, `Frontmatter.UpdatedAt = now.UTC().Format(time.RFC3339)`, and increment `Frontmatter.Revision` when modified.

### Pure reducer (`zarah/internal/memory/reduce.go`)

```go
func Reduce(repoID, remoteURL string, events []Event, now time.Time, cfg CompactionConfig, dedupThreshold float64) StateDoc
```

1. Deduplicate events with identical `Event.ID` (keep first after sorting).
2. Sort ascending by `(ev.ID, ev.MachineID)`.
3. Fold each event sequentially using `Supersedes`, exact/Jaccard dedup, and insertion.
4. Run `Compact(&doc, now, cfg)`.
5. Return deterministic `StateDoc`. Used both by `zarah reindex` checks and by the Phase 2 server reconciler (`012`).

### File locking & store (`zarah/internal/memory/store.go`)

```go
type Store struct { /* dataDir string; cfg CompactionConfig; dedupThreshold float64 */ }

func NewStore(dataDir string, cfg CompactionConfig, dedupThreshold float64) *Store
func (s *Store) ProjectDir(repoID string) string
func (s *Store) StatePath(repoID string) string
func (s *Store) LogDir(repoID string) string
func (s *Store) WithLock(repoID string, fn func() error) error
func (s *Store) LoadState(repoID string) (StateDoc, bool, error)
func (s *Store) WriteStateAtomic(doc StateDoc) ([]byte, error)
func (s *Store) Append(req AppendRequest) (AppendResult, error)
func (s *Store) AppendExactEvent(ev Event, remoteURL string, now time.Time) (bool, CompactionReport, error)
func (s *Store) LoadAllEvents(repoID string) ([]Event, error)
func (s *Store) CompactProject(repoID string, now time.Time) (CompactionReport, StateDoc, error)
```

- `WithLock` creates `projects/<repo-id>/` (`0755`), opens `.lock` (`O_CREATE|O_RDWR`, `0644`), acquires `syscall.Flock(fd, syscall.LOCK_EX)`, runs `fn()`, and releases via `LOCK_UN` + `Close`.
- When `repoID == projectid.GlobalRepoID` (`"_global"`), `Store` automatically selects `cfg.GlobalTokenBudget` (default `500` tokens / `2000` bytes) instead of `cfg.TokenBudget`.
- `AppendExactEvent` is used by `011` (pulling remote events) and `012` (server ingestion) to preserve original `Event.ID`, `Timestamp`, and `MachineID` without re-generating IDs.

### CLI commands

```text
zarah state [--project <dir>] [--repo-id <id>] [--global] [--json]
zarah append --type <DECISION|WIP|NEXT|DEAD_END> [--tag <t> ...] [--supersedes <id>] [--force] [--project <dir>] [--repo-id <id>] [--global] [--json] <content|->
```

- `--global`: shorthand for `--repo-id _global` (reads/writes `projects/_global/state.md` using `GlobalTokenBudget`).
- `zarah state`: prints raw `state.md` (or JSON `{ "repo_id", "exists", "revision", "token_estimate", "updated_at", "state_markdown" }` with `--json`). When no `state.md` exists, prints nothing and exits `0` (or `exists: false` with `--json`).
- `zarah append`: reads content from positional arg(s) or stdin when `-` is passed; validates; appends; prints `appended <event_id> (rev=<N>, tokens=<T>)` or `deduplicated -> <matched_id> (rev=<N>, tokens=<T>)` (or JSON of `AppendResult` with `--json`).
- Exit codes: `0` success, `1` I/O error, `2` validation/flag error.

## Acceptance

- `zarah/internal/memory/state_test.go`: `TestStateRoundTrip`, `TestStateEmptySectionsRenderNone`, `TestMultilineCollapsedInState`.
- `zarah/internal/memory/log_test.go`: `TestLogAppendAndParseRoundTrip`, `TestLogPreservesMultilineContent`.
- `zarah/internal/memory/dedup_test.go`: `TestCanonicalizeAndHash`, `TestJaccardSimilarity`, `TestDedupExactAndLexical`, `TestSupersedesReplacesTarget`.
- `zarah/internal/memory/compact_test.go`: `TestTTLExpirationWIPAndDeadEnd`, `TestFIFOCapsPerType`, `TestHardTokenBudgetEvictionOrder`, `TestReduceOrderIndependence`.
- `zarah/internal/memory/store_test.go`: `TestConcurrentAppendsNoCorruption` (16 goroutines appending concurrently), `TestAtomicStateWriteLeavesNoTmpFiles`, `TestGlobalScopeUsesGlobalTokenBudget`, `TestValidationRejectsOversizeAndBadTags`.
- Human-runnable checkpoint:
  - `make build` then run `./target/debug/zarah append --repo-id demo-000000000001 --type DECISION --tag arch "Use Go static binary"` followed by `./target/debug/zarah state --repo-id demo-000000000001` and verify frontmatter + `## Active Decisions`.
  - Repeat the same `append` command and verify `deduplicated ->` is reported.

## Out of scope

- SQLite FTS5 search index (`005`).
- MCP stdio server (`006`) and lifecycle hooks (`007`).
- Agent plugins (`008`), repository bootstrap (`009`), and cross-agent handoff (`010`).
- Offline spooling and remote sync (`011`, `012`), and Web console (`013`).

## Tasks

Check a box only in the change that implements that task. One change implements one task and stops. Set this spec to `done` in [INDEX.md](INDEX.md) only when every box is checked. Prefer one git commit per task. Keep each task atomic — do not join independent deliverables with "and".

- [x] 004.1 Define memory types and validation — add `zarah/internal/memory/types.go` and `types_test.go` covering `EventType`, `Event`, `StateDoc`, tag regex, content length limit, and `Supersedes` validation; verify `go test -v ./zarah/internal/memory/...` passes.
- [x] 004.2 Implement `state.md` codec — add `zarah/internal/memory/state.go` and `state_test.go` for deterministic YAML frontmatter + 3-section Markdown rendering and parsing; verify round-trip tests pass.
- [x] 004.3 Implement append-only `log/YYYY-MM-DD.md` codec — add `zarah/internal/memory/log.go` and `log_test.go` with delimited event comment headers and full parser; verify multiline round-trip tests pass.
- [ ] 004.4 Implement deterministic deduplication — add `zarah/internal/memory/dedup.go` and `dedup_test.go` for canonicalization, SHA-256 hash, tokenization, Jaccard similarity, and `Supersedes` handling; verify tests pass.
- [ ] 004.5 Implement compaction and pure `Reduce` — add `zarah/internal/memory/compact.go`, `reduce.go`, and `compact_test.go` enforcing TTL expiration, FIFO caps, hard 1,500-token ceiling, and order-independent reduction; verify tests pass.
- [ ] 004.6 Implement locked store and atomic I/O — add `zarah/internal/memory/store.go` and `store_test.go` covering `flock`, atomic `state.md` writes, `Append`, `AppendExactEvent`, `LoadAllEvents`, and `CompactProject`; verify `TestConcurrentAppendsNoCorruption` passes.
- [ ] 004.7 Wire `zarah state` and `zarah append` CLI commands — register `state` and `append` in `zarah/internal/cli/` with CLI tests; verify append → state → dedup checkpoint passes.
