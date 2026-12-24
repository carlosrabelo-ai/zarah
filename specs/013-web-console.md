# 013 — Web console

- Status: `done`
- Depends on: `004, 005, 010, 012`

## Goal

Provide an optional embedded read-only Web console (`zarah serve --web`) rendered with Go `html/template` and `embed.FS` to inspect `_global`, projects, `state.md`, active handoffs, logs, and FTS5 search results in a browser with zero external frontend dependencies.

## Invariants

From [000-constitution.md](000-constitution.md):

- Strictly opt-in (`--web` flag or `server.web_enabled: true`, default `false`).
- 100% read-only: exposes no mutation endpoints other than `/web/login` and `/web/logout`.
- Zero external JavaScript, CSS, fonts, or CDN assets; all templates and CSS are compiled into the binary via `embed.FS`.
- Every HTTP response sets `Content-Security-Policy: default-src 'self'; style-src 'self'; script-src 'none'; frame-ancestors 'none'`, `X-Content-Type-Options: nosniff`, and `Referrer-Policy: no-referrer`.
- All user/memory content is rendered strictly through Go `html/template` auto-escaping (immune to XSS).
- Session authentication verifies `server.token` via `subtle.ConstantTimeCompare` and signs an `HttpOnly; SameSite=Strict; Path=/web/` cookie with HMAC-SHA256.
- Route parameters (`repoID`, `date`) are strictly validated before touching the filesystem to eliminate path traversal.
- Post-`014` hardening: dashboard skips empty `.lock`-only directories; handoff-only projects (no `state.md` yet) appear on the dashboard and render `200 OK`; traversal check inspects only path components (allowing query strings such as `?q=v1..v2`); `renderPage` buffers template output before writing headers; login reads `r.PostFormValue("token")`, compares SHA-256 digests in constant time, sets `Secure` cookie when TLS or `X-Forwarded-Proto: https` is detected, and enforces per-IP rate limiting (10 failures / 1 min → `429 Too Many Requests` with `Retry-After`).

## Behavior

### Go package (`zarah/internal/web/`)

Embedded assets:

```go
//go:embed templates/*.html static/*.css
var assets embed.FS
```

API:

```go
package web

type Options struct {
	DataDir string
	Token   string
	Version string
	Store   *memory.Store
	Index   *index.Index
	Now     func() time.Time
}

func NewHandler(opts Options) (http.Handler, error)
```

Mounted at `/web/` via `server.Server.MountHandler("/web/", h)` when `opts.WebEnabled == true`.

### Session cookie auth

- `POST /web/login` reads form field `token` (max body `4096` bytes).
- Verifies `token` against `opts.Token` with `subtle.ConstantTimeCompare`.
- On success: generates cookie value `<unix-expiry>.<hex-hmac-sha256>` (key = `SHA-256("zarah-web-session:" + opts.Token)`, 12-hour TTL), sets `Set-Cookie: zarah_session=<value>; Path=/web/; HttpOnly; SameSite=Strict; Max-Age=43200`, redirects `303 See Other` to `/web/`.
- On invalid token: returns `401 Unauthorized` re-rendering the login page with message `Invalid token.`.
- `POST /web/logout` expires `zarah_session` (`Max-Age=-1`) and redirects `303 See Other` to `/web/login`.
- Unauthenticated `GET` requests to any protected `/web/*` route redirect `303 See Other` to `/web/login`.

### Routes

| Method & Path | Auth | Behavior |
| --- | --- | --- |
| `GET /web/static/style.css` | none | Serves embedded stylesheet (`text/css; charset=utf-8`) |
| `GET /web/login` | none | Minimal token sign-in form |
| `POST /web/login` | none | Validates Bearer token and issues HMAC cookie |
| `POST /web/logout` | cookie | Clears cookie and redirects to `/web/login` |
| `GET /web/` | cookie | Project dashboard (`_global` pinned first, then `projects/*` sorted by `updated_at` desc) showing `repo_id`, revision, `token_estimate / token_budget`, active handoff badge, and indexed event count |
| `GET /web/projects/{repoID}` | cookie | Displays frontmatter metadata, rendered `state.md` sections, active `handoff.md` card (if unconsumed and unexpired), and links to `log/YYYY-MM-DD.md` dates (newest first) |
| `GET /web/projects/{repoID}/log/{date}` | cookie | Displays parsed events for `YYYY-MM-DD` (validates strict `^\d{4}-\d{2}-\d{2}$`; returns `400 Bad Request` on invalid date, `404 Not Found` if file missing) |
| `GET /web/search` | cookie | Query params `?q=<query>&repo=<repoID>&type=<TYPE>`; executes FTS5 BM25 search (`limit = 25`) and renders ranked snippets |

- Invalid `repoID` (fails `projectid.IsValidRepoID`) returns `400 Bad Request`.
- Missing project on `/web/projects/{repoID}` returns `404 Not Found`.

### CLI wiring (`zarah serve --web`)

```text
zarah serve [--listen <host:port>] [--data-dir <dir>] [--token-env <VAR>] [--commit-interval <sec>] [--no-git] [--web]
```

- `--web`: enables the embedded console at `http://<listen>/web/` (ORed with `config.Server.WebEnabled`).

## Acceptance

- `zarah/internal/web/web_test.go`:
  - `TestUnauthenticatedRedirectsToLogin` (asserts `GET /web/` returns `303` to `/web/login` and `GET /web/login` returns `200` with strict CSP header).
  - `TestLoginCookieAndLogoutFlow` (invalid token returns `401`, valid token sets `HttpOnly`/`SameSite=Strict` cookie and unlocks dashboard, tampered cookie is rejected, logout clears cookie).
  - `TestDashboardProjectAndLogPages` (verifies `_global` pinned first, active `handoff.md` card displayed, project `state.md` sections and log events rendered).
  - `TestPathTraversalRejected400` (requests `../etc/passwd` and invalid dates like `2026-99-99`; asserts `400 Bad Request`).
  - `TestXSSPayloadAutoEscapedAndCSPHeader` (stores `<script>alert(1)</script>` event, verifies HTML output escapes it and CSP forbids scripts).
  - `TestSearchPageRendersFTSHits`.
- Human-runnable checkpoint:
  - Start `./target/debug/zarah serve --listen 127.0.0.1:17842 --web --data-dir "$(mktemp -d)"` with a 32+ byte `ZARAH_SERVER_TOKEN`; verify `curl -sI http://127.0.0.1:17842/web/` returns `303 See Other` and `curl -sI http://127.0.0.1:17842/web/login` returns `200 OK` with `Content-Security-Policy: ... script-src 'none'`.

## Out of scope

- Browser-based editing, deletion, or token management.
- Full bilingual README and Web console screenshots/guide (`014`).

## Tasks

Check a box only in the change that implements that task. One change implements one task and stops. Set this spec to `done` in [INDEX.md](INDEX.md) only when every box is checked. Prefer one git commit per task. Keep each task atomic — do not join independent deliverables with "and".

- [x] 013.1 Implement HMAC session auth and security headers — add `zarah/internal/web/auth.go` (`/web/login`, `/web/logout`, cookie signing/verification, CSP headers) and auth tests; verify tests pass.
- [x] 013.2 Implement embedded templates and read-only views — add `templates/*.html`, `static/style.css`, and `zarah/internal/web/web.go` covering dashboard, project view, handoff card, and log view with traversal tests; verify tests pass.
- [x] 013.3 Implement Web FTS5 search view and XSS test — add `/web/search` handler and template plus `TestXSSPayloadAutoEscapedAndCSPHeader` and `TestSearchPageRendersFTSHits` in `web_test.go`; verify `go test -v ./zarah/internal/web/...` passes.
- [x] 013.4 Wire `--web` flag into `zarah serve` — mount `web.NewHandler` at `/web/` via `server.MountHandler` in `zarah/internal/cli/` when `--web` or `server.web_enabled` is set; verify CLI checkpoint passes.
