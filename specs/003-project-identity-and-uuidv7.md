# 003 — Project identity and UUIDv7

- Status: `done`
- Depends on: `001, 002`

## Goal

Provide RFC 9562 monotonic UUIDv7 generation, path-agnostic project identity resolution with OpenSSH host alias normalization (`ssh -G`), reserved `_global` scope validation, and the `zarah id` CLI command.

## Invariants

From [000-constitution.md](000-constitution.md):

- `zarah/internal/uuidv7` uses only the Go standard library (`crypto/rand`, `encoding/binary`, `encoding/hex`, `sync`, `time`).
- `zarah/internal/projectid` is a leaf package importing only `atomicfile`, `gopkg.in/yaml.v3`, and the Go standard library.
- Project identity never hashes absolute checkout paths; equivalent SSH/HTTPS/OpenSSH-alias URLs resolve to the same `repo_id`.
- `ZARAH_NO_SSH_CONFIG=1` disables spawning `ssh -G`.
- Statement coverage for both `uuidv7` and `projectid` is ≥ 80%.

## Behavior

### UUIDv7 (`zarah/internal/uuidv7`)

- `type ID [16]byte` with `var Zero ID`, `String() string` (RFC 9562 lowercase 8-4-4-4-12), `Timestamp() time.Time`, `New() (ID, error)`, `Parse(s string) (ID, error)`, `Compare(a, b ID) int`.
- `NewGenerator(clock func() time.Time, rnd io.Reader) *Generator` produces thread-safe monotonic UUIDv7 values within the same millisecond using version `7` and RFC 9562 variant `10`.

### Remote URL normalization and OpenSSH alias resolution (`zarah/internal/projectid`)

- `const GlobalRepoID = "_global"`.
- `type SSHHostResolver func(ctx context.Context, host string) (hostname string, port string, ok bool)`.
- `ResolveSSHHost(ctx context.Context, host string) (hostname string, port string, ok bool)`: returns false when `ZARAH_NO_SSH_CONFIG=1`, rejects unsafe hosts (empty, leading `-`, or failing `^[a-zA-Z0-9._:-]+$`), runs `ssh -G -- <cleanHost>` with a 2s timeout and `GIT_TERMINAL_PROMPT=0`, and extracts the first effective `hostname` (lowercased) and `port`.
- `NormalizeRemoteURL(raw string) (string, string, error)` and `NormalizeRemoteURLWithSSH(raw string, resolver SSHHostResolver) (canonical string, slug string, err error)`: canonicalizes `git@host:owner/repo.git`, `ssh://`, `http://`, `https://`, and `git://` URLs (stripping credentials, default ports, `.git` suffix, lowercasing host/path, rewriting SSH hosts via `resolver`) and rejects empty or local filesystem paths.
- `SanitizeSlug(raw string) string`: produces a lowercase safe slug prefix.
- `IsValidRepoID(id string) bool`: accepts `"_global"` or `<slug>-<12hex>` matching safe path-traversal-free identifiers.

### Resolution chain, pinning, and registry (`zarah/internal/projectid`)

- `Resolve(dir string, dataDir string) (Identity, error)` follows the deterministic fallback chain:
  1. `.zarah-id` pin file (rejects `_global` and invalid IDs with `*InvalidZarahIDError`).
  2. Git `origin` remote URL normalized via `NormalizeRemoteURLWithSSH(..., ResolveSSHHost)` → `<slug>-<sha256[:12]>`.
  3. Any other single deterministic Git remote URL.
  4. Persistent `local-repos.yaml` mapping under `dataDir` (concurrency-safe via `atomicfile` + `flock`).
  5. Deterministic fallback slug from directory basename.
- `Pin(dir string, id Identity) (string, error)` atomically writes `.zarah-id` (refusing `_global`).

### CLI (`zarah/internal/cli/cmd_id.go`)

- `zarah id [--project <dir>] [--pin] [--json]`: resolves and prints `repo_id` (or full `Identity` JSON), optionally writing `.zarah-id` when `--pin` is set. Returns exit code `2` on invalid `.zarah-id` or flag errors.

## Acceptance

- `zarah/internal/uuidv7/uuidv7_test.go`: `TestUUIDv7RFC9562Layout`, `TestUUIDv7SameMillisecondMonotonic`, `TestUUIDv7ParseRejectsInvalid`.
- `zarah/internal/projectid/normalize_test.go`: `TestNormalizeRemoteURLEquivalence`, `TestNormalizeRemoteURLRejectsLocalAndEmpty`, `TestIsValidRepoIDAcceptsGlobal`, `TestSanitizeSlug`.
- `zarah/internal/projectid/ssh_config_test.go`: `TestParseSSHConfigOutput`, `TestResolveSSHHostRejectsUnsafeHost`, `TestNormalizeRemoteURLWithSSHEquivalence`.
- `zarah/internal/projectid/projectid_test.go`: `TestResolveFallbackChain`, `TestPinWritesZarahID`, `TestLocalRegistryConcurrentSafe`, `TestZarahIDRejectsGlobal`, `TestResolveGitOriginWithSSHAlias`.
- `zarah/internal/cli/cmd_id_test.go`: `TestIDCommand`.
- Checkpoint: `./target/debug/zarah id --json` prints valid JSON with `repo_id` and `source`; `./.make/check-coverage.sh` reports ≥ 80% for `uuidv7` and `projectid`.

## Out of scope

- Markdown store, event types, compaction, and history (`004`).
- SQLite FTS5 indexing and search (`005`).
- Diagnostics and project removal (`014`).

## Tasks

- [x] 003.1 Implement UUIDv7 package — add `zarah/internal/uuidv7/uuidv7.go` and `uuidv7_test.go` with RFC 9562 monotonic generation, parsing, and comparison.
- [x] 003.2 Implement URL normalization and slug rules — add `zarah/internal/projectid/normalize.go` and `normalize_test.go` including `GlobalRepoID` and `IsValidRepoID`.
- [x] 003.3 Implement OpenSSH alias resolution — add `zarah/internal/projectid/ssh_config.go` and `ssh_config_test.go` with bounded `ssh -G` execution and `ZARAH_NO_SSH_CONFIG=1` opt-out.
- [x] 003.4 Implement fallback resolution and registry — add `zarah/internal/projectid/projectid.go`, `registry.go`, and `projectid_test.go` supporting `.zarah-id` pinning and locked `local-repos.yaml`.
- [x] 003.5 Wire `zarah id` CLI command — add `zarah/internal/cli/cmd_id.go` and `cmd_id_test.go` supporting `--project`, `--pin`, and `--json`.
