# Design

## Context

Upstream desktop = Electron 13.2.1 shell (`public/app/client/electron/src`, 1,705 lines) around a React UI (`public/app/client/ui`, ~45k lines) that talks to a local CLI "core process" over HTTP on ports 19047/19048. The renderer's only native surface is a ~20-method `window.electron` preload bridge used at 19 call sites in 9 UI files. Auth to the core process rides on the window User-Agent: `EnvKeyCoreProc|Electron|<token>` (`main.ts:181`), token from the OS keyring. The CLI and envkey-source ship as per-platform tarballs on `envkey-releases` S3, minisign-signed (`minisign.pub` at repo root). Upstream is unmaintained; this fork is named `envk`.

## Goals / Non-Goals

**Goals:**
- Feature parity for self-host use: window/menu/lifecycle, bridge, core-process supervision, CLI install, auto-update.
- Zero changes to the 19 UI call sites; UI and `core` TS libs otherwise untouched.
- Installable, self-updating builds on Windows, macOS (x86_64 + aarch64), Linux.
- One spike gate before the rest is built: UA auth + core-process spawn in a Tauri window.

**Non-Goals:**
- Cloud billing (Stripe window) — deleted; EnvKey Cloud is dead.
- Mobile targets, differential/blockmap updates, npm publication of `envk` packages.
- Rewriting the UI or the crypto core.

## Decisions

1. **Tauri v2** (runtime 2.x, updater plugin 2.14.x) over staying on Electron or Rune: OS webview instead of bundled Chromium; updater, dialog, shell, single-instance, process plugins cover the shell's needs. Electron 13 is EOL; Rune is pre-release and would force a UI rewrite.
2. **Bridge shim.** `src-tauri/src/bridge.rs` exposes `tauri::command`s (`choose_file_path`, `choose_file`, `choose_dir`, `quit`, `ui_logger`, `report_error`, `report_error_dialog`, `download_and_install_upgrade`, `restart_with_latest_version`) and emits events (`upgrade-available|progress|complete|error`, `core-process-alive`, `lost-core-process`). A new UI module `public/app/client/ui/src/lib/desktop_bridge.ts` re-implements the `window.electron` object over `@tauri-apps/api` `invoke`/`listen` and assigns it to `window` at boot, so existing call sites compile unchanged. `openStripeForm`/`closeStripeForm`/`registerCloseStripeFormHandler` are dropped from the shim together with the UI's billing entry points (guarded by the existing `isElectron`-style flag).
3. **Sidecars from a fork-hosted mirror of frozen upstream artifacts.** The upstream `envkey-releases` S3 bucket was deleted after the wind-down (verified NoSuchBucket, task 2.2) — upstream tarballs and their `.minisig` files are unrecoverable. The fork mirrors the last known artifacts in its own release storage: CLI 2.5.0 (tarball provenance: sha256 cross-checked against the AUR `envkey-cli-bin` 2.5.0 record) and envkey-source 2.4.3. `fetch_sidecars.sh` pins both by sha256, supports `ENVKEY_ARTIFACTS_DIR` for local/mirror sources, and stays fail-closed; from the fork's first own build onward, artifacts are fork-minisigned (task 5.5) and the upstream-key trust path retires.
4. **Update feed.** New fork line `3.0.0`. Feed: `https://envk-releases.s3.amazonaws.com/desktop/latest.json` (Tauri format: `version`, `date`, `notes`, `platforms.<triple>.{url,signature}`), bundles signed with `tauri signer` keypair, pubkey embedded in `tauri.conf.json`. Old electron-updater `latest.yml` stays frozen for legacy installs; no v1-compatible artifacts. Upstream's minisign private key is unrecoverable (it lived in Envkey Inc's closed CodeBuild pipeline), so the fork mints its own minisign keypair for future CLI/envkey-source artifacts: install scripts trust fork + upstream keys during transition, verification becomes mandatory (upstream's skip-if-absent fallback is removed), and the secret key lives only in the fork's CI secret store.
5. **UA auth.** The core process gates on the User-Agent prefix **`EnvKey-Client`** (`CORE_PROC_AGENT_NAME`, `core/src/types/client/index.ts:136` — earlier drafts said `EnvKeyCoreProc`; code is authority). Format `EnvKey-Client|envk|<token>`, token derived in Rust exactly as `key_store.getCoreProcAuthToken` (keyring service/entry copied verbatim on macOS/Windows; the `conf` file fallback on Linux — the CLI never uses the OS keyring there). **Spike outcome (task 2.4, WebKitGTK): UA-on-navigation WORKS** — tauri/wry have no runtime UA setter, so the UA is applied through the raw webkit2gtk handle (`WebKitSettings.set_user_agent`, the same mechanism wry uses at creation) followed by a window reload; the preloader gate, the websocket handshake on 19048, and authenticated `/state` all accepted it. WebKitGTK quirk: `=` is rejected in UA values, so the token's plaintext JSON is space-padded to a multiple of 3 (base64 then needs no padding; `JSON.parse` ignores the spaces). **Same-origin ruling amended (task 2.4 finding):** the frozen core process serves **no UI** (routes: `/alive` `/state` `/action` `/stop` `/v1-*` only) — "navigate to the core process's UI URL" is impossible. The Decision-5 fallback is used instead, implemented as an injected initialization script (`src-tauri/src/bridge_stub.js`, replaced by the real bridge in 3.2) that routes the UI's `http://localhost:19047|19049` fetches through a Rust command (loopback-port-guarded, UA injected there): no CORS, and the UI source stays untouched. `frontendDist` remains the pre-core splash.
6. **Process supervision.** `core_proc.rs` spawns the sidecar (`core` subcommand), health-checks `http://127.0.0.1:19047` every 2s, and replaces `fkill :19047` with: graceful stop → `nix::sys::signal::kill` on the pid we spawned → last-resort `lsof -ti :19047` shell-out. We own the pid, so the pidfile dance upstream needed is unnecessary for our own process.
7. **Repo layout.** `src-tauri/` at repo root; `frontendDist` = an assembled directory: built `public/app/client/ui/dist` assets + a generated `index.html` shell (the UI webpack build emits no HTML — the old shell's `electron/src/index.html` is the reference to model). `public/app/client/electron/` deleted only after the parity checklist passes; `scripts/release/` holds feed generation + upload.
8. **Logging.** Desktop log at the platform app-log dir via `tauri::path`, same file-per-line format `@core/lib/utils/logger` used, so existing log-reading docs still apply.

## Risks / Trade-offs

- **WKWebView UA timing** (spike gate): RESOLVED on WebKitGTK (task 2.4) — runtime `WebKitSettings.set_user_agent` + reload works; the fetch-bridge fallback is in place and also covers the core process's missing CORS headers. macOS WKWebView is untested (its runtime UA path is a follow-up when mac builds are in scope); the bridge already removes the UA dependency for all fetches there, leaving only the websocket handshake UA.
- **WebKitGTK** on Linux lags Chromium on CSS/JS: expect cosmetic diffs; typestyle/React are safe. Mitigation: Linux pass is its own task group; AppImage + deb both produced.
- **Sidecar size**: CLI tarballs embed a Node runtime (~25 MB); total bundle lands ~40–60 MB — still far under 148 MB. Accepted.
- **Trademark adjacency**: `envk` ≈ EnvKey; fine for a community fork, revisit if the trademark holder objects.
- **Feed hosting**: S3 bucket + CloudFront is on the maintainer's dime; GitHub Releases is the free fallback with the same JSON shape.
- **Old installs orphaned**: Electron users never receive 3.x; documented in README as a fresh-install migration.

## Open Questions

- Feed host final choice (S3 vs GitHub Releases) — blocks only the release-CI task (7.x), not the app. Default: S3.
