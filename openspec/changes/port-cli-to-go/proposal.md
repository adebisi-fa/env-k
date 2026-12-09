# Proposal

## Why

The CLI is the last artifact that cannot ship as a static binary: it is TypeScript bundled by vercel/pkg (abandoned upstream), producing ~25 MB per-platform tarballs with an embedded Node runtime. envkey-source already proves the endgame in this repo — a static Go binary using the same NaCl primitives (`golang.org/x/crypto/nacl`) as the TS client. Porting the CLI (and the core process it hosts) to Go removes the last Node runtime from the fork's distribution, shrinks artifacts ~5x, and puts the whole client surface on one supported toolchain.

## What Changes

- New Go module `public/app/client/cli` (scaffolded as `cli-go`; the frozen TS oracle now lives at `public/app/client/cli-ts`) implementing the full CLI command surface (39 command groups, parity with frozen TS CLI 2.5.0) using cobra, reusing envkey-source's existing Go packages (`crypto`, `fetch`, `ws`, `trust`, `parser`) and adding the write-path protocol (config encryption, rolling keys, recovery flows).
- Go port of the **core process** (`envk core start|stop|status|restart`) honoring the existing `core-process-management` contract (health endpoint on 19047, version reporting, UA auth, keyring token) — no requirement changes to that capability; the port is validated against its existing scenarios.
- On-disk compatibility: same config dir, keyring entries, and `ENVKEY*` env vars as the TS CLI, so users swap binaries without re-login.
- **BREAKING** Distribution switches to fork-signed static Go binaries; the vercel/pkg build and Node runtime are retired. Desktop sidecars (from `migrate-desktop-to-tauri`) are replaced by the Go binaries.
- TS CLI source stays in the repo as the parity oracle (golden fixtures + differential tests are generated against it) but is no longer built or shipped.
- The Go core process ships an auth-mode seam: `ua` (the 2.5.0 User-Agent contract, default) and `token` (bearer token on HTTP + WebSocket, opt-in), plus the two local support routes a browser-hosted UI needs (log forwarding, error report). Browser-facing hardening (Origin allowlist, Host check, CORS/PNA) and UI de-bridging are deferred to the follow-on `web-access-core` change; the seam is disabled by default and changes no desktop behavior.

## Capabilities

### New Capabilities

- `cli-commands`: the user-facing CLI behavior contract — command groups, flags, exit codes, machine-readable output modes, and on-disk/keyring state compatibility with the frozen 2.5.0 TS CLI, shipped as self-contained static binaries.
- `core-process-browser-access`: the core process's configurable auth mode (`ua` default, `token` opt-in), loopback-only binding, authenticated shutdown, and the local UI support routes that replace desktop-shell IPC for a future browser-hosted UI. Non-parity: the TS core process has no browser access model.

### Modified Capabilities

None. `core-process-management` and `cli-tool-install` requirements are unchanged by this port (implementation swap only); browser access is additive under `core-process-browser-access`. If archive-time review finds the static-binary property belongs in `cli-tool-install`, re-slice it there after `migrate-desktop-to-tauri` is archived.

## Impact

- **New code**: `public/app/client/cli-go/` (Go module: cmd/, coreproc/, protocol write-path), parity harness `scripts/parity/`, CI cross-compile + signing jobs.
- **Non-parity additions**: auth-mode seam and local UI support routes in the Go core (see `core-process-browser-access`); the follow-on `web-access-core` change owns Origin/CORS/PNA hardening and UI de-bridging.
- **Modified**: `src-tauri` sidecar sourcing (build from source instead of upstream 2.5.0 tarballs), `install.sh` scripts (serve Go artifacts), release CI.
- **Frozen**: `public/app/client/cli` (TS, oracle only), `public/app/core` (TS, still used by the browser UI), API servers.
- **Sequencing**: starts after `migrate-desktop-to-tauri` is archived (its specs become the baseline the port must satisfy). The auth seam must land before cluster 4 (core process port) is considered done.
