# Tasks

## 1. Core hardening (Go, token mode)

- [x] 1.1 Add `ENVK_CORE_ALLOWED_ORIGINS` parsing to the core server config and reject token-mode requests whose `Origin` is missing or unlisted with 403 (before auth), with unit tests for allow/deny/no-origin
- [x] 1.2 Add the `Host` header check (localhost/127.0.0.1/origin hosts only) with tests proving a rebinding host gets 403 in token mode and UA mode is unaffected
- [x] 1.3 Implement CORS for allowlisted origins (methods + `Authorization` header, no credentials) and PNA preflight (`Access-Control-Request-Private-Network` → `Access-Control-Allow-Private-Network: true`), covered by handler tests
- [x] 1.4 Add a per-listener failed-token rate limiter (10/min → 429 + `Retry-After`) with a unit test on the counter window
- [x] 1.5 Add `envk core rotate-token` (new random token in the keyring envelope, old rejected) and test rotate → old 401 / new 200 against the in-process server

## 2. UI token transport (React)

- [x] 2.1 Detect browser mode (no `__TAURI_INTERNALS__`) in `root.tsx` and render a pairing form instead of the UA-token wait loop; store the submitted token in `sessionStorage` only
- [x] 2.2 Extend `@core/lib/core_proc` with a bearer mode: `Authorization: Bearer` on HTTP and `?token=` on the WebSocket handshake; keep the UA path byte-identical for desktop
- [x] 2.3 Update `scripts/frontend-index.html` CSP `connect-src` for the loopback origins used in browser mode and verify the desktop bundle is unchanged — verified: browser mode uses exactly the already-listed http://localhost:19047, ws://localhost:19048, http://localhost:19049; no CSP edit needed, index.html untouched
- [x] 2.4 Wrong-token UX: pairing form error + cleared storage; verify against a core running `ENVK_CORE_AUTH_MODE=token`

## 3. Gates and docs flip

- [x] 3.1 `go test ./...` in `public/app/client/cli` plus the 15 jest e2e suites green (UA parity untouched) — Go CLI suite green (`-race`); all 18 jest suites (15 e2e + 3 unit) run against the local community stack: **83/83 tests, 0 failed**. The suites import none of the changed modules (grep: no `core_proc`/UI imports in `public/app/tests`). Linux-Docker detail: the port-forwarded host IP reaches the API as the bridge gateway, which broke the firewall allowlist case; the local nginx proxy now sets `X-Forwarded-For: 127.0.0.1` only when the client supplies none and preserves explicit per-request overrides (firewall suite 4/4).
- [x] 3.2 Manual matrix: desktop (UA) unchanged; browser on the same host pairs, dispatches, and receives WS updates; browser from another host without a local core shows pairing, never a half-loaded console — browser legs verified with a Playwright script against a real token-mode core + built UI bundle (form shown, wrong token rejected, bearer on /state, WS open, reload reuses session, no-core error path); UA parity covered by the Go parity suite
- [x] 3.3 Security review of the Origin/Host/CORS/PNA matrix (second reviewer) before any docs flip — reviewer found two LOWs, both fixed: `null`/non-http origins rejected in the allowlist parser, `Vary: Origin` on CORS responses; rebinding, normalization, CORS, token logging, rotation caching, and sessionStorage claims verified clean
- [x] 3.4 Remove the preview labels from docs `install/web-hosting`, `components`, and `architecture` rollout notes; document `ENVK_CORE_ALLOWED_ORIGINS` and `rotate-token`
