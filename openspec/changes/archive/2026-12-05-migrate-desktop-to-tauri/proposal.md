# Proposal

## Why

EnvKey upstream was wound down (cloud shut down 2025-02-01) and its desktop app is frozen on Electron 13.2.1 — an EOL Chromium with years of unpatched CVEs and a 148 MB installer. This fork (`envk`) keeps the self-hostable secrets platform usable, and the cheapest way to a maintainable desktop app is to replace the Electron shell with a Tauri v2 Rust shell while leaving the 45k-line React UI, the TS crypto core, and the CLI untouched.

## What Changes

- Replace `public/app/client/electron` (1,705 lines of Electron main-process TS) with a new `src-tauri/` Rust shell.
- The React UI (`public/app/client/ui`) and shared core (`public/app/core`) are unchanged except one file: the preload bridge is replaced by a TS shim implementing the same `window.electron` API over Tauri `invoke`/events, so the 19 UI call sites never change.
- The CLI and envkey-source ship as bundled sidecar binaries, sourced from a fork-hosted mirror of the frozen upstream artifacts (the upstream S3 bucket was deleted after the wind-down — see design Decision 3), pinned by sha256 with provenance recorded.
- **BREAKING** Auto-update moves from electron-updater (`latest.yml` + blockmaps) to the Tauri updater plugin (signed `latest.json` manifest). Old Electron builds cannot update into a Tauri build; the fork starts a new version line at **3.0.0** and users install fresh.
- **BREAKING** The cloud-billing Stripe window is removed (EnvKey Cloud no longer exists).
- App identity renames to `envk` (window title, binary names, updater feed); README identifies it as a fork of envkey/envkey.

## Capabilities

### New Capabilities

- `desktop-shell`: main window, app menu, single-instance, and platform lifecycle behavior.
- `desktop-bridge`: the limited native API surface exposed to the UI (dialogs, quit, logging, error reporting, event delivery) and the renderer's isolation from direct native access.
- `core-process-management`: starting, health-checking, version-upgrading, and restarting the local CLI core process the UI talks to over localhost HTTP.
- `cli-tool-install`: installing and updating the CLI and envkey-source on the user's machine from signed release artifacts.
- `desktop-updates`: self-update of the desktop app against a signed update feed.

### Modified Capabilities

None — `openspec/specs/` is empty; this change establishes the baseline specs for the desktop app.

## Impact

- **New code**: `src-tauri/` (Rust crate: window/lifecycle, bridge commands, core-process supervisor, CLI installer, updater wiring), `scripts/release/` (feed generation + artifact upload), CI workflow for 3-platform builds.
- **Deleted**: `public/app/client/electron/` (after parity), `stripe_form*.html`.
- **Modified**: `public/app/client/ui` gains the bridge shim module (replaces preload injection); root `package.json` gains Tauri CLI devDep; UI webpack build output feeds `src-tauri` `frontendDist`.
- **Untouched**: `public/app/core`, `public/app/client/cli`, `public/sdks`, API servers.
- **External**: new S3 (or GitHub Releases) updater feed path; Tauri updater signing keypair; macOS codesign/notarization credentials.
