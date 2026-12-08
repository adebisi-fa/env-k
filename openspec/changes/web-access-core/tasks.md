# Tasks

## 1. Core hardening (Go, token mode)

- [ ] 1.1 Add `ENVK_CORE_ALLOWED_ORIGINS` parsing to the core server config and reject token-mode requests whose `Origin` is missing or unlisted with 403 (before auth), with unit tests for allow/deny/no-origin
- [ ] 1.2 Add the `Host` header check (localhost/127.0.0.1/origin hosts only) with tests proving a rebinding host gets 403 in token mode and UA mode is unaffected
- [ ] 1.3 Implement CORS for allowlisted origins (methods + `Authorization` header, no credentials) and PNA preflight (`Access-Control-Request-Private-Network` → `Access-Control-Allow-Private-Network: true`), covered by handler tests
- [ ] 1.4 Add a per-listener failed-token rate limiter (10/min → 429 + `Retry-After`) with a unit test on the counter window
- [ ] 1.5 Add `envk core rotate-token` (new random token in the keyring envelope, old rejected) and test rotate → old 401 / new 200 against the in-process server

## 2. UI token transport (React)

- [ ] 2.1 Detect browser mode (no `__TAURI_INTERNALS__`) in `root.tsx` and render a pairing form instead of the UA-token wait loop; store the submitted token in `sessionStorage` only
- [ ] 2.2 Extend `@core/lib/core_proc` with a bearer mode: `Authorization: Bearer` on HTTP and `?token=` on the WebSocket handshake; keep the UA path byte-identical for desktop
- [ ] 2.3 Update `scripts/frontend-index.html` CSP `connect-src` for the loopback origins used in browser mode and verify the desktop bundle is unchanged
- [ ] 2.4 Wrong-token UX: pairing form error + cleared storage; verify against a core running `ENVK_CORE_AUTH_MODE=token`

## 3. Gates and docs flip

- [ ] 3.1 `go test ./...` in `public/app/client/cli-go` plus the 15 jest e2e suites green (UA parity untouched)
- [ ] 3.2 Manual matrix: desktop (UA) unchanged; browser on the same host pairs, dispatches, and receives WS updates; browser from another host without a local core shows pairing, never a half-loaded console
- [ ] 3.3 Security review of the Origin/Host/CORS/PNA matrix (second reviewer) before any docs flip
- [ ] 3.4 Remove the preview labels from docs `install/web-hosting`, `components`, and `architecture` rollout notes; document `ENVK_CORE_ALLOWED_ORIGINS` and `rotate-token`
