# 009 — Repository bootstrap

- Status: `done`
- Depends on: `003, 004, 005`

## Goal

Deterministically seed initial project memory for existing repositories from manifests, README/AGENTS docs, and recent Git history via `zarah bootstrap` without calling any LLM.

## Invariants

From [000-constitution.md](000-constitution.md):

- 100% zero-LLM deterministic extraction; zero external API or network calls.
- Strictly read-only on the target repository (never modifies tracked or untracked files inside the repository).
- Secret safety: never opens `.env`, `.env.*`, `*.key`, `*.pem`, `credentials*`, or `secrets*`; drops any extracted line matching secret prefixes/patterns (`AKIA[0-9A-Z]{16}`, `sk-`, `ghp_`, `gho_`, `-----BEGIN `, `password=`, `token=`, `api_key=`).
- Idempotent via `memory.Store` deduplication: running `zarah bootstrap` twice appends zero duplicate entries on the second run.
- Seeded output respects the `1500`-token `state.md` budget via standard compaction.

## Behavior

### Go package (`zarah/internal/bootstrap/`)

```go
package bootstrap

type Options struct {
	ProjectDir string
	DataDir    string
	MachineID  string
	MaxCommits int // default 10, clamped to [0, 50]
	DryRun     bool
	OnAppend   func(ev memory.Event, remoteURL string) error
	Now        func() time.Time
}

type SeedEvent struct {
	Type    memory.EventType `json:"type"`
	Content string           `json:"content"`
	Tags    []string         `json:"tags"`
	Source  string           `json:"source"` // e.g., "go.mod", "README.md", "git-log"
}

type Report struct {
	RepoID        string      `json:"repo_id"`
	DryRun        bool        `json:"dry_run"`
	Proposed      int         `json:"proposed"`
	Appended      int         `json:"appended"`
	Deduplicated  int         `json:"deduplicated"`
	TokenEstimate int         `json:"token_estimate"`
	Events        []SeedEvent `json:"events,omitempty"`
}

func Analyze(rootDir string, maxCommits int) ([]SeedEvent, error)
func Run(ctx context.Context, opts Options, store *memory.Store, idx *index.Index) (Report, error)
```

### Deterministic extractors (`Analyze`)

1. **Stack & manifest extractor (`zarah/internal/bootstrap/manifests.go`)**:
   - Inspects root files when present (max 64 KiB read per file):
     - `go.mod`: extracts `module <name>` and `go <ver>`.
     - `Cargo.toml`: extracts `[package]` `name` and `edition`.
     - `package.json`: extracts `name`, `engines.node` (if present), and script names (max 8).
     - `pyproject.toml`: extracts `[project]` `name` and `requires-python`.
     - `Makefile`: extracts documented `target: ## desc` names (max 12).
     - `Dockerfile` / `docker-compose.yml` / `compose.yaml`: notes presence only.
   - Emits a single compact `DECISION` (`tags: ["bootstrap", "stack"]`, `≤ 512` bytes). Skips if none of those files exist.

2. **Overview extractor (`zarah/internal/bootstrap/docs.go`)**:
   - Inspects `README.md` (if present, max 64 KiB read).
   - Extracts the first `# <Title>` heading and the first plain-text paragraph (stripping Markdown badge images `[![...](...)](...)`, standalone `<img>` HTML tags, and fenced code blocks).
   - Filters lines through the secret guard; truncates summary to `≤ 512` UTF-8 bytes at a word boundary.
   - Emits one `DECISION` (`tags: ["bootstrap", "overview"]`).
   - If `AGENTS.md` exists, emits a concise `DECISION` (`tags: ["bootstrap", "conventions"]`) summarizing its top-level H2 headings (max 8 headings, never full file text).

3. **Recent Git history extractor (`zarah/internal/bootstrap/gitlog.go`)**:
   - Runs `git -C <rootDir> log -n <MaxCommits> --no-merges --pretty=format:%h%x09%cs%x09%s` with `GIT_TERMINAL_PROMPT=0` (and skips cleanly if `MaxCommits == 0`, not a Git repo, or zero commits).
   - Optionally reads latest tag via `git -C <rootDir> describe --tags --abbrev=0`.
   - Filters commit subjects through the secret guard, drops empty subjects, trims total content to `≤ 768` bytes.
   - Emits one `DECISION` (`tags: ["bootstrap", "git"]`) listing latest tag (if any) and recent commit summaries (`<short-hash> (<YYYY-MM-DD>): <subject>`).

### Runner (`Run`)

1. Resolves `repoID` via `projectid.Resolve(opts.ProjectDir, opts.DataDir)`.
2. Calls `Analyze(id.RootDir, opts.MaxCommits)`.
3. If `opts.DryRun == true`, returns `Report` with `Proposed` and `Events` without modifying disk or SQLite.
4. For each `SeedEvent`, calls `store.Append(...)` and upserts non-deduplicated events into `idx` (`idx.UpsertEvent`, best-effort auto-rebuild if `NeedsRebuild()`).
5. Returns `Report` with `Appended`, `Deduplicated`, and final `TokenEstimate`.

### CLI command (`zarah bootstrap`)

```text
zarah bootstrap [--project <dir>] [--commits <N>] [--dry-run] [--json]
```

- `--project <dir>`: repository directory to scan (defaults to CWD).
- `--commits <N>`: number of recent non-merge commits to summarize (default `10`, valid range `0..50`).
- `--dry-run`: prints proposed seed events without writing to disk.
- `--json`: prints JSON encoding of `Report`.
- Exit codes: `0` success, `1` I/O/SQLite error, `2` invalid flags or out-of-range `--commits`.

## Acceptance

- `zarah/internal/bootstrap/bootstrap_test.go`:
  - `TestExtractGoAndNodeManifests` (fixture repos with `go.mod`, `Makefile`, `package.json`).
  - `TestExtractReadmeSkipsBadgesAndSecrets` (verifies badge stripping, `.env` never read, and `sk-` / `ghp_` / `AKIA` lines dropped).
  - `TestExtractGitLogAndNoGitFallback` (tests repo with commits + tag, empty repo, and non-Git directory).
  - `TestBootstrapIdempotentOnRerun` (first run appends N events; second run reports `appended: 0, deduplicated: N`).
  - `TestBootstrapDryRunWritesNothing` (asserts `projects/<repo-id>/` is not created).
- Human-runnable checkpoint:
  - Create a temp Git repo with `go.mod`, `README.md`, and 2 commits; run `make build && ./target/debug/zarah bootstrap --project "$TMP" --dry-run --json` (verifies proposed events, zero writes), then run without `--dry-run` and confirm `./target/debug/zarah state --project "$TMP"` shows `[bootstrap,stack]`, `[bootstrap,overview]`, and `[bootstrap,git]`.

## Out of scope

- LLM-based summarization or semantic wiki synthesis (forbidden by constitution).
- Cross-agent session handoff (`010`).
- Offline spool and remote HTTP/REST sync (`011`, `012`).
- Embedded Web console (`013`).
- Full bilingual documentation (`014`).

## Tasks

Check a box only in the change that implements that task. One change implements one task and stops. Set this spec to `done` in [INDEX.md](INDEX.md) only when every box is checked. Prefer one git commit per task. Keep each task atomic — do not join independent deliverables with "and".

- [x] 009.1 Implement manifest and README extractors with secret guard — add `zarah/internal/bootstrap/secrets.go`, `manifests.go`, `docs.go`, and unit tests covering badge stripping and secret filtering; verify tests pass.
- [x] 009.2 Implement Git history extractor — add `zarah/internal/bootstrap/gitlog.go` handling tags, non-merge commits, empty repos, and non-Git fallback with tests; verify tests pass.
- [x] 009.3 Implement bootstrap runner with idempotency and FTS5 upsert — add `zarah/internal/bootstrap/bootstrap.go` and `bootstrap_test.go` covering `--dry-run`, rerun deduplication, and index upsert; verify `go test -v ./zarah/internal/bootstrap/...` passes.
- [x] 009.4 Wire `zarah bootstrap` CLI command — register `bootstrap` (`--project`, `--commits`, `--dry-run`, `--json`) in `zarah/internal/cli/` with CLI test; verify end-to-end temp-repo checkpoint passes.
