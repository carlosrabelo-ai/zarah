# 003 — Project identity and UUIDv7

- Status: `implementing`
- Depends on: `001, 002`

## Goal

Resolve any working directory into a path-agnostic deterministic `repo_id` and generate strictly monotonic RFC 9562 UUIDv7 event identifiers, exposed through `zarah id`.

## Invariants

From [000-constitution.md](000-constitution.md):

- `zarah/internal/uuidv7` and `zarah/internal/projectid` are leaf packages; neither imports `memory`, `index`, `mcp`, `hooks`, `spool`, `syncclient`, or `server`.
- Project identity never depends on the absolute checkout path when a `.zarah-id`, Git remote, or Git root commit exists.
- `git` invocations always pass `GIT_TERMINAL_PROMPT=0` and never invoke a shell interpreter.
- Fallback local IDs for repositories without remotes or commits are stored in `<data-dir>/local-repos.yaml` so zarah never dirties the user's working tree unless `--pin` is explicitly requested.
- External dependencies remain restricted to the standard library plus `gopkg.in/yaml.v3`.

## Behavior

### RFC 9562 UUIDv7 (`zarah/internal/uuidv7/uuidv7.go`)

```go
package uuidv7

type ID [16]byte

var Zero ID

type Generator struct {
	// unexported mutex, clock func() time.Time, rand io.Reader, lastMS uint64, lastSeq uint16
}

func NewGenerator(clock func() time.Time, rnd io.Reader) *Generator
func New() (ID, error) // package-level default generator using time.Now and crypto/rand.Reader
func (g *Generator) Next() (ID, error)
func Parse(s string) (ID, error)
func (id ID) String() string // 36-char lowercase hyphenated RFC 9562 format
func (id ID) Time() time.Time // UTC millisecond timestamp extracted from bits 0..47
func (id ID) IsZero() bool
func Compare(a, b ID) int // lexicographical byte comparison (equivalent to string & time order)
```

#### Bit layout and monotonicity

- Bits `0..47`: 48-bit big-endian Unix timestamp in milliseconds (`uint64(t.UnixMilli())`).
- Bits `48..51`: 4-bit version `0b0111` (7).
- Bits `52..63`: 12-bit `rand_a` sequence counter (`0..4095`).
- Bits `64..65`: 2-bit variant `0b10` (RFC 9562).
- Bits `66..127`: 62-bit cryptographic random payload `rand_b`.
- Same-millisecond monotonicity: if `nowMS <= lastMS`, keep `ms = lastMS` and increment `lastSeq`. If `lastSeq` overflows `4095`, advance `ms = lastMS + 1` and reset `lastSeq = 0`. When `nowMS > lastMS`, set `ms = nowMS` and seed `lastSeq` from random bits masked to `0x07FF` (leaving headroom for bursts without overflow).
- `Parse(s)` validates exact length 36, hyphen positions `8,13,18,23`, lowercase/uppercase hex acceptance (normalized to lowercase on `String()`), version nibble `7`, and variant top two bits `0b10`; otherwise returns `invalid uuidv7 "<value>"`.

### Project identity (`zarah/internal/projectid/projectid.go`)

```go
package projectid

type Identity struct {
	RepoID    string `json:"repo_id"`
	Slug      string `json:"slug"`
	Hash      string `json:"hash"`
	Source    string `json:"source"`
	RemoteURL string `json:"remote_url,omitempty"`
	RootDir   string `json:"root_dir"`
}

const GlobalRepoID = "_global"

func IsValidRepoID(id string) bool // true if id == GlobalRepoID OR matches ^[a-z0-9][a-z0-9-]{0,31}-[0-9a-f]{12}$
func SanitizeSlug(raw string) string // lowercase, non-[a-z0-9-] -> '-', collapse '-', trim '-', max 32 chars, fallback "repo"
func NormalizeRemoteURL(raw string) (canonical string, slug string, err error)
func Resolve(dir string, dataDir string) (Identity, error)
func Pin(dir string, id Identity) (string, error) // writes .zarah-id in id.RootDir
```

#### Remote URL normalization (`NormalizeRemoteURL`)

Supported input schemes:

- SCP-like SSH: `git@github.com:Org/Repo.git`
- `ssh://`: `ssh://git@github.com:22/Org/Repo.git`
- `https://` / `http://`: `https://user:token@github.com:443/Org/Repo/`
- `git://`: `git://host.example/Org/Repo.git`

Normalization steps:

1. Trim whitespace. Reject empty strings (`empty remote url`) and `file://` or bare local filesystem paths (`unsupported local remote url: <raw>`).
2. Convert SCP-like `user@host:path` (where no `://` exists and `:` precedes any `/`) into `ssh://user@host/path`.
3. Parse via `net/url.Parse`. Require non-empty host and non-empty path.
4. Lowercase host; strip default ports (`:22` for `ssh`, `:443` for `https`, `:80` for `http`, `:9418` for `git`); preserve non-default ports.
5. Strip userinfo (`user:pass@`).
6. Lowercase path, collapse repeated `/`, trim leading and trailing `/`, and strip a single trailing `.git` suffix (if present). Reject if resulting path is empty (`remote url has empty repository path: <raw>`).
7. `canonical` = `<host>/<path>` (e.g., `github.com/carlosrabelo/zarah`).
8. `slug` = `SanitizeSlug(path.Base(path))`.
9. `hash` = first 12 lowercase hex chars of `SHA-256(canonical)`.
10. `RepoID` = `<slug>-<hash>`.

#### 5-tier resolution fallback chain (`Resolve`)

1. Determine `absDir` via `filepath.Abs(dir)` and resolve symlinks with `filepath.EvalSymlinks` when possible.
2. Run `git -C <absDir> rev-parse --show-toplevel` (with `GIT_TERMINAL_PROMPT=0`).
   - **If inside a Git repo (`rootDir` found):**
     1. **Pinned `.zarah-id`**: If `<rootDir>/.zarah-id` exists, read trimmed first line; validate `IsValidRepoID`. Return `Source: "zarah-id"`. Invalid content returns `invalid .zarah-id at <path>: <content>`.
     2. **`origin` remote**: Run `git -C <rootDir> remote get-url origin`. If exit `0` and `NormalizeRemoteURL` succeeds, return `Source: "git-origin"` and `RemoteURL: canonical`.
     3. **First remote alphabetically**: Run `git -C <rootDir> remote`, sort names ascending, pick the first whose URL normalizes via `NormalizeRemoteURL`. Return `Source: "git-remote:<name>"`.
     4. **Root commit hash**: Run `git -C <rootDir> rev-list --max-parents=0 HEAD`, sort hashes ascending, take the first `rootHash`. Compute `canonical = "git-root:" + rootHash`, `slug = SanitizeSlug(filepath.Base(rootDir))`, `hash = sha256Hex(canonical)[:12]`. Return `Source: "git-root-commit"`.
     5. **Local registry fallback** (repo has zero remotes and zero commits): Acquire an advisory exclusive `syscall.Flock` on `<dataDir>/.local-repos.lock` around reload-merge-atomic-write of `<dataDir>/local-repos.yaml` (`map[string]string`) so concurrent agent startups in a new directory never race. Look up `rootDir`; if absent, compute `slug = SanitizeSlug(filepath.Base(rootDir))`, `hash = sha256Hex("local:" + hostname + ":" + rootDir)[:12]`, persist atomically (`tmp + fsync + rename`), and return `Source: "local-registry"`.
   - **If NOT inside a Git repo:**
     1. Walk upward from `absDir` looking for `.zarah-id` (stop at `$HOME` or filesystem root `/`). If found and valid, return `Source: "zarah-id"` with `RootDir` set to the directory containing `.zarah-id`.
     2. Otherwise look up/persist `absDir` in `<dataDir>/local-repos.yaml` and return `Source: "local-registry"`.

#### Pinning (`Pin`)

Writes `<id.RepoID>\n` atomically (mode `0644`) to `<id.RootDir>/.zarah-id` and returns the written path. Subsequent `Resolve` calls on any machine sharing that directory use tier 1 (`zarah-id`).

### CLI command (`zarah id`)

```text
zarah id [--project <dir>] [--json] [--pin]
```

- `--project <dir>`: Directory to resolve (defaults to process CWD).
- `--json`: Prints indented JSON of `Identity` to stdout.
- `--pin`: Writes `.zarah-id` in the resolved `RootDir` and prints the `repo_id` (or JSON if `--json` is also set).
- Default output (no `--json`): prints `<repo_id>\n` to stdout.
- Exit codes: `0` success, `1` I/O/Git error, `2` invalid flag or invalid `.zarah-id`.

## Acceptance

- `zarah/internal/uuidv7/uuidv7_test.go`:
  - `TestUUIDv7RFC9562Layout` (version nibble `7`, variant bits `0b10`, 36-char format, round-trip `Parse`/`String`/`Time`).
  - `TestUUIDv7SameMillisecondMonotonic` (generates 5,000 IDs at fixed clock timestamp, verifies overflow advance and strict ascending order).
  - `TestUUIDv7ParseRejectsInvalid` (wrong length, bad version, bad variant, bad hyphens).
- `zarah/internal/projectid/projectid_test.go`:
  - `TestNormalizeRemoteURLEquivalence` (verifies SCP SSH, `ssh://:22`, `https://user@`, trailing slash, mixed case, and missing `.git` all yield identical `RepoID`).
  - `TestNormalizeRemoteURLRejectsLocalAndEmpty`.
  - `TestResolveFallbackChain` (using `t.TempDir()` + `git init`: `.zarah-id` override, `origin` remote, non-`origin` remote, commit-only repo, empty repo with zero commits/remotes, non-Git directory, different checkout paths yielding the same `RepoID`).
  - `TestIsValidRepoIDAcceptsGlobal` (verifies `IsValidRepoID("_global")` returns `true`, while `_other` and path traversal strings return `false`).
  - `TestPinWritesZarahID`.
- Human-runnable checkpoint:
  - `TMP=$(mktemp -d) && make build && ./target/debug/zarah id --project "$TMP" --json` outputs valid JSON with `repo_id`, `slug`, `hash`, `source`, and `root_dir`.
  - `make quality` exits `0`.

## Out of scope

- Markdown storage (`state.md` and `log/YYYY-MM-DD.md`), deduplication, and compaction (`004`).
- Derived SQLite FTS5 search index (`005`).
- MCP stdio server (`006`) and lifecycle hooks (`007`).
- Agent plugins (`008`), repository bootstrap (`009`), and cross-agent handoff (`010`).
- Offline spool and HTTP/REST sync (`011`, `012`), and Web console (`013`).

## Tasks

Check a box only in the change that implements that task. One change implements one task and stops. Set this spec to `done` in [INDEX.md](INDEX.md) only when every box is checked. Prefer one git commit per task. Keep each task atomic — do not join independent deliverables with "and".

- [x] 003.1 Implement UUIDv7 package — add `zarah/internal/uuidv7/uuidv7.go` and `uuidv7_test.go` with monotonic same-ms generation, parsing, and time extraction; verify `go test -v ./zarah/internal/uuidv7/...` passes.
- [x] 003.2 Implement remote URL normalization — add `zarah/internal/projectid/normalize.go` and `normalize_test.go` handling SSH/HTTPS/HTTP/git schemes, default port stripping, and slug sanitization; verify `go test -v ./zarah/internal/projectid/...` passes.
- [x] 003.3 Implement 5-tier repository resolution and local registry — add `zarah/internal/projectid/projectid.go` (`.zarah-id`, `origin`, first remote, root commit, `<data-dir>/local-repos.yaml`) plus `Pin` and table-driven `projectid_test.go`; verify `go test -v ./zarah/internal/projectid/...` passes.
- [ ] 003.4 Wire `zarah id` CLI subcommand — register `id` with `--project`, `--json`, and `--pin` in `zarah/internal/cli/` with tests; verify `make build && ./target/debug/zarah id --json` outputs valid identity JSON.
