# Proposal

## Why

The web UI is the fork's primary management surface, but a browser can only
use it today through the desktop shell: the UI gates on the
`EnvKey-Client|…` User-Agent token (settable only by the Tauri webview) and
the core process accepts that UA token or, as an opt-in seam, a bearer token
(`ENVK_CORE_AUTH_MODE=token`). The shipped `core-process-browser-access` spec
deliberately deferred the browser hardening to this follow-on: without an
Origin allowlist, Host check, CORS and Private Network Access handling, token
mode is unsafe to expose, and the UI has no code path to present a bearer
token. Until both sides land, "web UI" means "desktop app window" and every
static deploy (Vercel/Netlify/Cloudflare Pages/Surge, `deploy/web`) is a
labeled preview.

## What Changes

- **Core hardening (Go, token mode only):**
  - `Origin` allowlist: token-mode requests must carry an `Origin` from a
    configured set (`ENVK_CORE_ALLOWED_ORIGINS`, comma-separated); missing or
    unknown origins are rejected `403` before any route runs.
  - `Host` header check: accept only `localhost`/`127.0.0.1` (and configured
    origins' hosts) — DNS-rebind guard.
  - CORS for the paired origin (methods, `Authorization` header,
    `Access-Control-Allow-Credentials: false`) and Private Network Access
    preflight (`Access-Control-Request-Private-Network` →
    `Access-Control-Allow-Private-Network: true`).
  - Failed-auth rate limit on token attempts (per-listener counter, e.g. 10
    wrong tokens/minute → 429 with `Retry-After`).
  - `envk core rotate-token` command: new pairing token, old one invalid.
- **UI token transport (React):**
  - Browser mode detection (no `__TAURI_INTERNALS__`): replace the UA-token
    gate in `root.tsx` with a pairing step — paste the `envk core token`
    value once, keep it in `sessionStorage`.
  - Send it as `Authorization: Bearer` on core HTTP and `?token=` on the
    WebSocket handshake (browsers cannot set WS headers).
  - CSP in `scripts/frontend-index.html` allows the loopback origins.
- **Docs flip:** remove the preview labels from `install/web-hosting`,
  `components`, and `architecture` rollout notes once both sides ship.

## Capabilities

### New Capabilities

- `ui-browser-transport`: the browser UI's pairing flow and bearer-token
  transport to the local core, replacing the desktop UA contract for
  browser-hosted sessions.

### Modified Capabilities

- `core-process-browser-access`: token mode gains origin/host enforcement,
  CORS + PNA, rate limiting, and token rotation (delta below).

## Impact

- **Code:** `public/app/client/cli-go/internal/coreproc/server` (middleware),
  `internal/cmd/core.go` (rotate-token), `public/app/client/ui` (root.tsx,
  core_proc client), `scripts/frontend-index.html`.
- **Compatibility:** `ua` mode is untouched — desktop and CLI keep the frozen
  2.5.0 contract. Token mode stays opt-in; nothing changes for deployments
  that never set `ENVK_CORE_AUTH_MODE=token`.
- **Security review:** this is the change that makes browser access
  defensible; the Origin/Host/CORS/PNA matrix needs a review pass before the
  docs flip.
- **Parity:** the TS core never had token mode; the Go port owns this surface.
  The jest e2e suites must stay green (they exercise UA mode).
