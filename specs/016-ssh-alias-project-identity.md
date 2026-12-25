# 016 — SSH alias resolution in project identity

- Status: `implementing`
- Depends on: `003`

## Goal

Resolve OpenSSH host aliases (such as `git@github-ai.com:org/repo.git`) through `ssh -G` during `projectid.Resolve` so clones using SSH config aliases produce the same `repo_id` as canonical `git@github.com:org/repo.git` and `https://github.com/org/repo.git` URLs.

## Invariants

From [000-constitution.md](000-constitution.md):

- `zarah/internal/projectid` remains a leaf package with zero import cycles and zero new external dependencies.
- `NormalizeRemoteURL(raw string)` remains 100% pure with zero subprocess execution.
- SSH alias resolution runs only for SSH remote schemes (`ssh://` and SCP-like `user@host:path`), never for `https://`, `http://`, or `git://`.
- `ssh` invocations never use a shell interpreter, never perform network traffic, pass `--` before the host argument, and run under a bounded `2s` `context.WithTimeout` via `exec.CommandContext`.
- Unsafe hosts (starting with `-` or containing characters outside `[a-zA-Z0-9._:-]`) are rejected before invoking `ssh -G` to prevent option injection.
- Missing `ssh`, command failure, timeout, or `ZARAH_NO_SSH_CONFIG=1` falls back silently and deterministically to the original host from the remote URL.
- `zarah/internal/projectid` statement coverage remains ≥ 80%.

## Behavior

### SSH host resolver (`zarah/internal/projectid/ssh_config.go`)

```go
package projectid

import "context"

// SSHHostResolver resolves an OpenSSH host alias to its effective hostname and port.
type SSHHostResolver func(ctx context.Context, host string) (hostname string, port string, ok bool)

// ResolveSSHHost runs `ssh -G -- <host>` with a bounded timeout to extract effective
// hostname and port settings from the local OpenSSH configuration.
func ResolveSSHHost(ctx context.Context, host string) (hostname string, port string, ok bool)

// NormalizeRemoteURLWithSSH behaves like NormalizeRemoteURL, additionally rewriting
// SSH remote hosts (SCP-like and ssh://) through resolver when provided.
func NormalizeRemoteURLWithSSH(raw string, resolver SSHHostResolver) (canonical string, slug string, err error)
```

- `ResolveSSHHost(ctx, host)`:
  1. Returns `("", "", false)` immediately when `os.Getenv("ZARAH_NO_SSH_CONFIG") == "1"` or when `strings.TrimSpace(host)` is empty.
  2. Trims surrounding `[` and `]` if present for IPv6 literals, then validates `host` does not start with `-` and matches `^[a-zA-Z0-9._:-]+$`; otherwise returns `("", "", false)`.
  3. Derives a bounded context (`context.WithTimeout(ctx, 2*time.Second)`) and executes `exec.CommandContext(tctx, "ssh", "-G", "--", host)` with `GIT_TERMINAL_PROMPT=0` and empty stdin.
  4. Parses output line by line (case-insensitive key matching), capturing the first non-empty `hostname <value>` and `port <value>` entries.
  5. Returns `(strings.ToLower(hostname), port, hostname != "")`; any execution or lookup error returns `("", "", false)`.

- `NormalizeRemoteURLWithSSH(raw, resolver)`:
  1. Rejects empty, `file://`, and bare local filesystem paths using the exact same rules and error strings as `NormalizeRemoteURL`.
  2. Detects whether the input is an SSH remote (`toSCPLikeSSH` returned `true`, or parsed scheme is `ssh`).
  3. When `resolver != nil` and the remote is SSH:
     - Calls `resolver(context.Background(), origHost)`.
     - If `ok && resolvedHost != ""`, replaces the host with `strings.ToLower(resolvedHost)`.
     - If the original URL did not specify an explicit port and `resolvedPort != ""` and `resolvedPort != "22"`, sets the effective port to `resolvedPort`; port `"22"` is stripped as the default SSH port.
  4. Completes normalization identically to `NormalizeRemoteURL` (`<hostPart>/<cleanPath>`, sanitized slug, empty-path rejection).

### Integration in `zarah/internal/projectid/projectid.go`

- Define package-level variable `var sshHostResolver SSHHostResolver = ResolveSSHHost` for deterministic unit testing.
- Update `identityFromRemote(rawURL, source, rootDir string)` to call `NormalizeRemoteURLWithSSH(rawURL, sshHostResolver)` instead of `NormalizeRemoteURL(rawURL)`.

### Test environment isolation

- Set `ZARAH_NO_SSH_CONFIG=1` inside `TestMain` in `zarah/internal/cli/cli_test.go` and in `.make/test.sh` so CLI tests never depend on the developer's `~/.ssh/config`.

## Acceptance

- `zarah/internal/projectid/ssh_config_test.go`:
  - `TestParseSSHConfigOutput` (extracts lowercase `hostname` and `port`, takes first matching directive, ignores unrelated options).
  - `TestResolveSSHHostRejectsUnsafeHost` (rejects `-oProxyCommand=x`, spaces, semicolons, empty host, and respects `ZARAH_NO_SSH_CONFIG=1`).
  - `TestNormalizeRemoteURLWithSSHEquivalence` (verifies `git@github-ai.com:Org/Repo.git` and `ssh://git@github-ai.com/Org/Repo.git` match `git@github.com:Org/Repo.git` and `https://github.com/Org/Repo.git`; non-default resolved port is preserved; resolved port `22` is stripped; `https://`, `http://`, and `git://` never call the resolver; `ok=false` falls back to original host).
- `zarah/internal/projectid/projectid_test.go`:
  - `TestResolveGitOriginWithSSHAlias` (stubs `sshHostResolver`, initializes two temp repos — one with `git@github-ai.com:org/repo.git`, one with `https://github.com/org/repo.git` — and asserts both return the exact same `RepoID` and canonical `RemoteURL`).
- Human-runnable checkpoint:
  - `go test -cover ./zarah/internal/projectid/...` passes with coverage ≥ 80%.
  - In a clone whose `origin` uses an OpenSSH alias targeting `github.com`, `make build && ./target/debug/zarah id --project . --json` reports `remote_url` with `github.com/...`.

## Out of scope

- Rewriting `.git/config` or adding custom SSH config file parsers beyond OpenSSH `ssh -G`.
- Diagnostics and project administration CLI commands (`017`).
- Continuous integration workflow (`018`).
- Public documentation updates (`019`).

## Tasks

Check a box only in the change that implements that task. One change implements one task and stops. Set this spec to `done` in [INDEX.md](INDEX.md) only when every box is checked. Prefer one git commit per task. Keep each task atomic — do not join independent deliverables with "and".

- [x] 016.1 Implement `ResolveSSHHost` and `NormalizeRemoteURLWithSSH` — add `zarah/internal/projectid/ssh_config.go` with host safety validation, bounded `ssh -G -- <host>` lookup, and unit tests in `zarah/internal/projectid/ssh_config_test.go`; verify tests pass.
- [x] 016.2 Wire SSH alias resolution into `projectid.Resolve` — update `identityFromRemote` in `zarah/internal/projectid/projectid.go` to use `NormalizeRemoteURLWithSSH` via testable `sshHostResolver` and add `TestResolveGitOriginWithSSHAlias` in `projectid_test.go`; verify tests pass.
- [ ] 016.3 Isolate `ZARAH_NO_SSH_CONFIG=1` in test harnesses — set `ZARAH_NO_SSH_CONFIG=1` in `zarah/internal/cli/cli_test.go` (`TestMain`) and `.make/test.sh`; verify `go test -cover ./zarah/internal/projectid/...` is ≥ 80% and `make quality` exits `0`.
