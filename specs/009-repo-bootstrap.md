# 009 — Repository bootstrap

- Status: `done`
- Depends on: `002, 003, 004, 005`

## Goal

Provide deterministic, zero-LLM repository seeding (`zarah bootstrap`) that extracts initial project decisions and context from manifests, README files, and recent non-merge Git commits while blocking sensitive files and redacting secrets.

## Invariants

From [000-constitution.md](000-constitution.md):

- Zero-LLM deterministic extraction; no external calls.
- Sensitive filenames (`.env`, private keys, credential files) and symlinks resolving to sensitive paths are never read.
- Secret patterns (API keys, bearer tokens, modern provider tokens) are detected via `ContainsSecret` and omitted/redacted without false positives on ordinary words.
- File reads are bounded at `maxReadBytes = 64 * 1024` (64 KiB); Git log summaries are bounded at `maxGitLogBytes = 768`.
- Re-running `zarah bootstrap` is idempotent via deterministic deduplication.
- `--dry-run` performs zero writes to store or index.

## Behavior

### Secret guard (`zarah/internal/bootstrap/secrets.go`)

- `IsSensitiveFile(name string) bool`: blocks `.env*`, `*.key`, `*.pem`, `credentials.json`, and related secret files.
- `ContainsSecret(line string) bool`: detects modern token prefixes and credential assignments while avoiding false positives on common English identifiers.
- Bounded symlink-safe file reader refuses sensitive symlink targets.

### Extractors (`manifests.go`, `docs.go`, `gitlog.go`)

- `manifests.go`: inspects `go.mod`, `package.json`, `Cargo.toml`, `pyproject.toml`, and similar manifests to extract stack/module/dependency seed events.
- `docs.go`: inspects `README.md` skipping badges, images, HTML noise, and secret-bearing lines to extract a concise project overview seed event.
- `gitlog.go`: runs bounded `git log --no-merges` for up to `maxCommits` (default `DefaultMaxCommits = 10`, max `50`), degrading gracefully when the directory is not a Git repository.

### Orchestrator (`bootstrap.go`)

- `Analyze(rootDir string, maxCommits int) ([]SeedEvent, error)` collects deterministic seed events without writing.
- `Run(ctx context.Context, opts Options, store *memory.Store, idx *index.Index) (Report, error)` resolves `repo_id`, skips writes when `DryRun` is true, appends non-deduplicated events to `store`, and updates `idx`.

### CLI (`zarah/internal/cli/cmd_bootstrap.go`)

- `zarah bootstrap [--project <dir>] [--commits <0..50>] [--dry-run] [--json]`.
- Rejects `--commits` outside `0..50` with exit code `2`.

## Acceptance

- `zarah/internal/bootstrap/bootstrap_test.go`: `TestExtractGoAndNodeManifests`, `TestExtractReadmeSkipsBadgesAndSecrets`, `TestExtractGitLogAndNoGitFallback`, `TestBootstrapIdempotentOnRerun`, `TestBootstrapDryRunWritesNothing`, `TestSecretsNoFalsePositiveOnWords`, `TestSecretsDetectsModernTokens`, `TestReadFileBoundedBlocksSensitiveSymlink`.
- `zarah/internal/cli/cmd_bootstrap_test.go`: `TestBootstrapCommand`.
- Checkpoint: run `./target/debug/zarah bootstrap --dry-run --json` inside the repository and confirm structured seed events without modifying store files.

## Out of scope

- Cross-agent handoffs (`010`).
- Syncing seeded events to a remote server (`011`, `012`).

## Tasks

- [x] 009.1 Implement secret detector and bounded file reader — add `zarah/internal/bootstrap/secrets.go` rejecting sensitive files/symlinks and secret tokens.
- [x] 009.2 Implement manifest, README, and Git log extractors — add `manifests.go`, `docs.go`, and `gitlog.go`.
- [x] 009.3 Implement bootstrap orchestrator and tests — add `bootstrap.go` and `bootstrap_test.go` covering dry-run, idempotency, and secret safety.
- [x] 009.4 Wire `zarah bootstrap` CLI command — add `zarah/internal/cli/cmd_bootstrap.go` and `cmd_bootstrap_test.go`.
