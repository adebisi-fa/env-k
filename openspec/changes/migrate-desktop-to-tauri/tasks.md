# Tasks

## 1. Fork bootstrap

- [x] 1.1 Rebrand `README.md` to envk (title, one-line "fork of envkey/envkey", install docs pointing at fork artifacts) and verify the README states fork lineage and no EnvKey Cloud signup references remain
- [x] 1.2 Run `npm ci` at repo root and build the UI (`webpack` in `public/app/client/ui`) and verify the UI bundle output directory exists with the built assets
- [x] 1.3 Add `@tauri-apps/cli` and `@tauri-apps/api` to root devDependencies and verify `npx tauri --version` prints a 2.x version

## 2. Tauri scaffold and spike gate

- [x] 2.1 Scaffold `src-tauri/` (`tauri.conf.json`: productName `envk`, version `3.0.0`, `frontendDist` → built UI dist, main window max 1400x800 / min 850x650 / centered / bg `#404040`, default capabilities) and verify `npx tauri dev` opens a window rendering the built UI
- [x] 2.2 Write `scripts/release/fetch_sidecars.sh` to download upstream `envkey-cli_2.5.0_<platform>.tar.gz` and envkey-source, verify each `.minisig` against `minisign.pub`, and place target-triple-named binaries in `src-tauri/binaries/` registered as `externalBin`; verify `minisign -V` passes for both and `tauri dev` still builds
- [x] 2.3 Implement `core_proc::start_core` (spawn sidecar `core` subcommand, poll `http://127.0.0.1:19047` health, 60s timeout) and verify a dev launch reaches the UI login screen with the core process answering
- [x] 2.4 Set the window User-Agent `EnvKeyCoreProc|envk|<token>` (token via `keyring` crate) before navigation and verify the core process accepts an authenticated request end to end — SPIKE GATE: if WKWebView applies the UA too late, implement the UI fetch-wrapper fallback from design.md Decision 5 and record the outcome in design.md

## 3. Bridge

- [x] 3.1 Implement bridge commands in `src-tauri/src/bridge.rs`: `choose_file_path`, `choose_file`, `choose_dir` (dialog plugin), `quit` (process plugin), `ui_logger` (append to app-log file), `report_error` (spawn sidecar `core report-error`), `report_error_dialog`; verify with `cargo test` for the log-append and CLI-spawn argument logic and a manual dialog smoke test
- [x] 3.2 Create `public/app/client/ui/src/lib/desktop_bridge.ts` assigning the `window.electron` shim over `invoke`/`listen` (drop `openStripeForm`/`closeStripeForm`/`registerCloseStripeFormHandler` and hide the billing entry points) and verify the UI builds and the 19 existing `window.electron` call sites are untouched (`git diff` shows no edits in `components/`)
- [x] 3.3 Wire shell→UI events (`upgrade-available|progress|complete|error`, `core-process-alive`, `lost-core-process`) with a dev-only emit-test command and verify each registered UI handler fires (visible in UI console/log)

## 4. Core process management

- [x] 4.1 Implement the health-monitor loop (2s interval; on death emit `lost-core-process`, restart, emit `core-process-alive`) with an injectable health check and verify `cargo test` covers alive→lost→alive transitions
- [x] 4.2 Implement stale-version upgrade (query running core version; if older than bundled: graceful stop → kill owned pid → last-resort `lsof -ti :19047` kill → start bundled version) and verify by starting an old core manually, launching the app, and seeing the bundled version answer the health check
- [ ] 4.3 Show a native error dialog with failure details when the core process cannot start within timeout and verify by pointing the core path at a failing binary and observing the dialog instead of a silent exit

## 5. CLI tool install

- [x] 5.1 Port the installed-vs-bundled version check for CLI and envkey-source to `cli_install.rs` and verify `cargo test` covers missing/outdated/current cases
- [x] 5.2 Implement offline install from bundled sidecars (copy to user bin dir, chmod, per-platform PATH handling) and verify with a temp-HOME run that `envkey` and `envkey-source` execute afterward
- [x] 5.3 Implement the S3 download path (reqwest + minisign-verify against the embedded pubkey, reject on mismatch) and verify `cargo test` rejects a tampered-artifact fixture before touching the filesystem
- [ ] 5.4 Run the install check in the background at startup without blocking window render and verify a dev launch with no CLI installed shows the UI immediately and installs the CLI within seconds
- [x] 5.5 Generate a fork minisign keypair (secret stored outside the repo, e.g. CI secret store), replace the embedded `MINISIGN_PUBKEY` in the CLI and envkey-source `install.sh` scripts with the fork key while keeping the upstream key trusted for the pinned 2.5.0 artifacts, and remove the skip-verification-if-minisign-absent fallback so installs fail closed; verify an unsigned or upstream-key-signed-but-fork-expected artifact is rejected and a fork-signed artifact installs

## 6. Desktop updates

- [ ] 6.1 Register the updater plugin (embedded pubkey, feed endpoint config) plus periodic check loop and menu "Check for Updates" with up-to-date feedback and verify a menu check against a local static feed reports "up to date"
- [ ] 6.2 Implement user-confirmed download/install with progress and error events to the UI and verify against a local feed serving a bumped build: progress events arrive, the app restarts into the new version, and a broken download yields an update-error event
- [ ] 6.3 Write `scripts/release/make_update_feed.sh` (`tauri signer sign` each bundle, emit Tauri-format `latest.json` with `version/date/notes/platforms`) and verify the generated JSON parses and matches the schema the 6.2 flow consumes

## 7. Packaging and release CI

- [ ] 7.1 Add a CI workflow (3-OS matrix, `tauri-action`, sidecar fetch step, artifact upload) and verify one green run produces a Windows installer, macOS dmg/zip (x86_64 + aarch64), and Linux AppImage + deb
- [ ] 7.2 Wire macOS codesign + notarization via repo secrets, skipping gracefully when absent, and verify the CI mac artifact notarizes (notarytool status accepted) when secrets are set
- [ ] 7.3 Add the feed publish step (upload bundles + `latest.json` per design default S3) and verify a clean install auto-updates to the published version from a prior build

## 8. Integration and platform hardening

- [ ] 8.1 Run the full parity checklist on Windows, macOS, and Linux against all five capability specs (shell, bridge, core process, CLI install, updates) and record pass/fail per scenario in the change notes
- [ ] 8.2 Do a WebKitGTK visual pass on Linux and verify cosmetic diffs are fixed or explicitly documented
- [ ] 8.3 Delete `public/app/client/electron/`, the stripe form remnants, and the electron devDependencies after 8.1 passes, and verify desktop builds still succeed and no desktop-path file references electron

## Workflow follow-up

- Archive the change (`openspec archive migrate-desktop-to-tauri`) after review so the five capability specs become the project baseline.
- Verify archived specs with `openspec list --specs`.
