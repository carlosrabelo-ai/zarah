# 013 — Web console

- Status: `done`
- Depends on: `002, 004, 005, 010, 012`

## Goal

Provide the optional embedded read-only Web console mounted at `/zarah/` (`zarah serve --web`) with HMAC cookie auth, strict CSP, search filters, event history timelines, and the `zarah ui` browser launcher.

## Invariants

From [000-constitution.md](000-constitution.md):

- Mounted strictly under `BasePath = "/zarah"` (`MountPath = "/zarah/"`).
- All HTML/CSS assets are embedded via `embed.FS` (`templates/*.html`, `static/style.css`); zero external CDN assets or JavaScript.
- Security headers on every response: `Content-Security-Policy: default-src 'self'; style-src 'self'; script-src 'none'; frame-ancestors 'none'`, `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer`.
- `html/template` auto-escapes all user/memory content.
- `rejectTraversal` inspects only the URL path component (`RawPath`, `Path`, `RequestURI` before `?`) for `..` / `%2e%2e`, returning `400` on traversal while keeping search queries like `?q=v1..v2` valid.
- Strictly read-only (no mutation routes besides `/zarah/login` and `/zarah/logout`).

## Behavior

### Session authentication (`zarah/internal/web/auth.go`)

- `sessionCookieName = "zarah_session"`, `sessionTTL = 12h`, `sessionMaxAge = 43200`.
- `POST /zarah/login`: form-only (body capped at `4096` bytes), verifies SHA-256 token digest in constant time, sets `HttpOnly` HMAC-signed cookie (`Secure` when TLS or `X-Forwarded-Proto: https`), and rate-limits failures per client IP (`10` failures per minute → HTTP `429`).
- `POST /zarah/logout`: requires active session and clears cookie.
- Unauthenticated HTML page requests redirect (`303`) to `/zarah/login`.

### Routes and templates (`web.go`, `timefmt.go`, `static/style.css`, `templates/*.html`)

- Display timezone: `Options.Location` defaults to `time.Local` and is configured via `zarah serve --timezone <IANA>`, `ZARAH_TIMEZONE`, or `server.timezone` (validated via `config.LoadLocation` with embedded `time/tzdata`). `timefmt.go` renders timestamps in the active timezone using `<time datetime="<RFC3339-UTC>" title="...">`, keeping storage and API payloads strictly UTC.
- Templates: `layout.html`, `login.html`, `dashboard.html`, `project.html`, `log.html`, `search.html`, `history.html` (zero inline `style=` attributes; explicit `:visited` rules prevent browser-default purple visited links; light/dark theme via `prefers-color-scheme`; semantic badges and `<progress>` budget bars).
- `GET /zarah/static/style.css`: serves embedded stylesheet.
- `GET /zarah/{$}`: lists projects (prioritizing `_global`, hiding empty `.lock`-only directories, showing handoff-only projects, revision, token budget, and active handoff badge).
- `GET /zarah/projects/{repoID}`: renders `state.md`, active `handoff.md`, and daily log links (returns `200` for handoff-only projects).
- `GET /zarah/projects/{repoID}/log/{date}`: validates `YYYY-MM-DD` and lists events with links to their history timeline.
- `GET /zarah/projects/{repoID}/history/{eventID}`: validates `repoID` and UUIDv7 `eventID` (`400` on invalid), renders `Store.EventHistory` nodes chronologically with lifecycle status badges.
- `GET /zarah/search`: queries `index.Index` supporting `q`, `repo`, `type`, `tag`, `since`, and `until` query parameters.

### Browser launcher CLI (`zarah/internal/cli/cmd_ui.go`)

- `zarah ui [--url <base-url>] [--project <dir>] [--repo-id <id>] [--global] [--print]`.
- Resolves base URL from `--url`, `cfg.Sync.ServerURL`, or `cfg.Server.Listen` (mapping `""`/`0.0.0.0` to `127.0.0.1` and `::` to `::1`), appends `/zarah/` (or `/zarah/projects/<repoID>`), prints the URL, and opens it via `xdg-open` / `gio` / `wslview` (or `open` / `rundll32`) unless `--print` is set.

## Acceptance

- `zarah/internal/web/web_test.go`: `TestUnauthenticatedRedirectsToLogin`, `TestLoginCookieAndLogoutFlow`, `TestDashboardProjectAndLogPages`, `TestPathTraversalRejected400`, `TestXSSPayloadAutoEscapedAndCSPHeader`, `TestSearchPageRendersFTSHits`, `TestSearchWebTagAndTimeFilters`, `TestDashboardHidesEmptyLockOnlyDirectory`, `TestSearchQueryWithDoubleDotAllowed`, `TestHandoffOnlyProjectRenders200`, `TestLoginPostFormOnlyAndSecureCookie`, `TestLoginRateLimit429`, `TestWebHistoryPageAndInvalidID400`, `TestTimezoneFormattingAndVisitedLinkStyles`.
- `zarah/internal/cli/cmd_ui_test.go`: `TestUICommand`.
- Checkpoint: run `./target/debug/zarah ui --url http://127.0.0.1:7842 --print` and verify it prints `http://127.0.0.1:7842/zarah/`.

## Out of scope

- Diagnostics and project admin commands (`014`).
- Full bilingual documentation (`015`).

## Tasks

- [x] 013.1 Implement HMAC cookie auth and security headers — add `zarah/internal/web/auth.go` with constant-time login, `Secure` flag, CSP, and rate limiting (`429`).
- [x] 013.2 Implement read-only Web routes and embedded assets — add `web.go`, `static/style.css`, and `templates/{layout,login,dashboard,project,log,search,history}.html`.
- [x] 013.3 Wire Web console tests — add `zarah/internal/web/web_test.go` covering auth, traversal, XSS/CSP, filters, handoff-only projects, and history timelines.
- [x] 013.4 Implement `zarah ui` CLI command — add `zarah/internal/cli/cmd_ui.go` and `cmd_ui_test.go` resolving `/zarah/` and project deep-links.
