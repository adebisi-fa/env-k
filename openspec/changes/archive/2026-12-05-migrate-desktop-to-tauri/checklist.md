# Parity checklist — `migrate-desktop-to-tauri`

Every scenario from the five capability specs × three OSes. Linux was walked
against the running app on 2026-12-05 (host quirks per the SDD ledger: Xvfb,
`GDK_BACKEND=x11`, sandbox HOME, port handoff where the user daemon was
replaced). Windows/macOS have no host here: rows are `PENDING-HOST` (code is
cross-platform or platform-gated, runtime unproven) or
`IMPL-NO-RUNTIME-PROOF` (platform code implemented and compile-verified only).

Evidence pointers: `E<n>` = task report in `.superpowers/sdd/tasks/`
(task-*-report.md); `R-<name>` = run log kept next to that report
(`task-81-*.log/png`, UUID-masked; gitignored workspace, not committed).
Capture caveat: R-second2.log is empty and R-A/A2/B/runD lack the raw
xwininfo/exit-marker output cited in S1/S2/S4/S5 — those rows were re-run and
verified live (numbers match the sizing formula), but raw output wasn't
preserved.

## Host prerequisites to finish Windows/macOS

1. **Fork GitHub remote + runner access** — the release workflow (7.1–7.3) has
   never executed; win/mac bundles have never been built anywhere.
2. **Sidecar mirror** (`ENVKEY_ARTIFACTS_DIR`) — upstream envkey S3 is dead;
   `fetch_sidecars.sh` only pins `linux_amd64` today. Needs `windows_amd64`
   (CLI 2.5.0 + envkey-source 2.4.3) and `darwin_arm64` + `darwin_amd64`
   artifacts with sha256 pins.
3. **Apple Developer credentials** (cert .p12 + APPLE_ID/PASSWORD/TEAM_ID) for
   codesigned, notarized mac builds (7.2 wiring is in place, unproven).
4. **Windows**: any `x86_64-pc-windows-msvc` host with the WebView2 runtime
   (preinstalled on Win 10+); nsis bundling via CI.
5. **Update feed**: S3 bucket + `TAURI_SIGNING_PRIVATE_KEY` CI secret (7.3
   prerequisites) before win/mac updater e2e can run.
6. **UA runtime proofs** (this task implemented the win/mac UA attach,
   compile-verified only): WKWebView `customUserAgent` timing vs the websocket
   handshake, and WebView2 `ICoreWebView2Settings3::SetUserAgent` on the
   installed runtime — see `ua_auth.rs`.

## desktop-shell

| # | Scenario | Linux | Evidence | Windows | macOS |
|---|---|---|---|---|---|
| S1 | First launch: ~95% work area capped 1400x800, centered, title "envk", bundled UI | PASS (fixed in 8.1) | R-runA: 1216x800 on 1280x1024; E2.1 window png | PENDING-HOST (same code path) | PENDING-HOST |
| S2 | Small display → min 850x650 | PASS (fixed in 8.1) | R-runB: 850x650 on 800x600 Xvfb | PENDING-HOST | PENDING-HOST |
| S3 | Bundled UI only, no remote document | PASS | E2.1/E2.4 page-load logs (dev server / asset origin only) | PENDING-HOST | PENDING-HOST |
| S4 | Second launch focuses existing window | PASS (fixed in 8.1) | R-second2: second instance exit 0, single window. Caveat: plugin is D-Bus-session based; with no reachable session bus it fails open (upstream behavior) | PENDING-HOST (plugin uses CreateMutex) | PENDING-HOST (flock impl) |
| S5 | Last window closed → process exits | PASS | R-runD: `xdotool windowclose` → PROCESS-EXITED (Tauri default) | PENDING-HOST (same default) | N/A — spec: mac stays alive; **IMPL-GAP**: no `RunEvent::Reopen` handler, window is built once in `setup()` |
| S6 | Dock click after close (macOS) recreates window | — | — | — | **PENDING-HOST + IMPL-GAP**: reopen→recreate-window not implemented; needs a `RunEvent::Reopen` handler rebuilding the `main` window (window-builder code is reusable) |
| S7 | Menu: version item + Check for Updates | PASS | E6.1 (up-to-date dialog png), E7.3 log | PENDING-HOST | PENDING-HOST (mac menu bar unproven) |

## desktop-bridge

| # | Scenario | Linux | Evidence | Windows | macOS |
|---|---|---|---|---|---|
| B1 | Save-file dialog returns chosen path | PASS | E3.1 (save/open/dir dialog pngs + smoke log) | PENDING-HOST (rfd win backend) | PENDING-HOST |
| B2 | Cancel any dialog → no path, no error | PASS | E3.1 cancel tests | PENDING-HOST | PENDING-HOST |
| B3 | Quit from UI terminates app | PASS* | E3.1 (`quit` → `exit(0)`). *Divergence vs spec wording "and stops the core process": the daemonized core survives quit — TS parity (Electron `before-quit` also only stops the update loop). Flag for final review | PENDING-HOST | PENDING-HOST |
| B4 | UI log batch appended to desktop log file | PASS | E3.1 tests + E3.3 live log | PENDING-HOST | PENDING-HOST |
| B5 | Error report runs CLI `core report-error` | PASS | E3.1 (`report_error_args_builds_ts_flags` + smoke) | PENDING-HOST (win `.exe` path in 5.2 resolution) | PENDING-HOST |
| B6 | CLI missing → logged, UI not crashed | PASS | E3.1 (`Couldn't find CLI` test) | PENDING-HOST | PENDING-HOST |
| B7 | Event delivery to registered handlers | PASS | E3.3 (six `on …` lines in live UI console) | PENDING-HOST | PENDING-HOST |
| B8 | No native access beyond bridge | PASS | E3.2 (webview has no node/shell access; only registered invokes; capability ACL) | PENDING-HOST | PENDING-HOST |

## core-process-management

| # | Scenario | Linux | Evidence | Windows | macOS |
|---|---|---|---|---|---|
| C1 | Clean start: spawn → health check → UI interactive | PASS | E4.1 sandbox run (spawn, not adopt) + E2.4 login window | PENDING-HOST | PENDING-HOST |
| C2 | Already-running core adopted, UI notified | PASS* | E5.4 regression ("already running — adopting"). *Startup-path `core-process-alive` emit intentionally omitted (TS parity: UI no-op there; E4.1 note) | PENDING-HOST | PENDING-HOST |
| C3 | Core fails to start → native error dialog, no silent exit | PASS (fixed in 8.1 — task 4.3 landed here) | R-runC: dialog png ("EnvKey encountered an error on startup" + failure detail) + app-log line `app ready start from core fail`; app continues on splash (TS parity) | PENDING-HOST (rfd) | PENDING-HOST (rfd) |
| C4 | Core killed → lost event → restart → alive event | PASS | E4.1 kill -9 smoke, live UI handlers | PENDING-HOST | PENDING-HOST |
| C5 | Stale core replaced by bundled version | PASS | E4.2 e2e (stub 1.0.0 → bundled 2.5.0 answers) | PENDING-HOST. Note: last-resort port kill uses `lsof` (unix); win/mac rely on the HTTP `/stop` rung — gap noted | PENDING-HOST (same note) |
| C6 | Auth token via window User-Agent accepted by core | PASS | E2.4 (UA attach, `/state` 200, ws handshake; cross-language crypto tests); R-runA bridge traffic | **IMPL-NO-RUNTIME-PROOF**: WebView2 `ICoreWebView2Settings3::SetUserAgent` + `Navigate` reload implemented in 8.1, compiles for `x86_64-pc-windows-msvc` | **IMPL-NO-RUNTIME-PROOF**: WKWebView `customUserAgent` + `reload` implemented in 8.1, compiles for `aarch64-apple-darwin`; ws-handshake UA timing unproven (2.4 carry-forward) |

## cli-tool-install

| # | Scenario | Linux | Evidence | Windows | macOS |
|---|---|---|---|---|---|
| I1 | CLI not installed → bundled installed on PATH | PASS | E5.4 dev run (missing → installed in 26 ms) | PENDING-HOST (`~/bin` + `.exe` implemented in 5.2) | PENDING-HOST (`/usr/local/bin`, `$HOME/bin` fallback per 5.2 ruling) |
| I2 | CLI outdated → upgraded to bundled | PASS (re-run in 8.1) | R-runD: fake 1.0.0/2.0.0 → Outdated verdict → bundled 2.5.0/2.4.3 installed, `--version` verified | PENDING-HOST | PENDING-HOST |
| I3 | Tampered artifact → discarded, not installed | PASS | E5.3 tests (`tampered_artifact_rejected_nothing_written`, wrong-key) | PENDING-HOST (pure-Rust verify, platform-independent) | PENDING-HOST |
| I4 | Verifier unavailable → fail closed | PASS | E5.3 (missing-sig + unparseable-key tests) + E5.5 scripts (minisign-absent hard error) | PENDING-HOST | PENDING-HOST |
| I5 | Offline install from bundled binaries | PASS | E5.2/E5.4 (sidecar copy, no network) | PENDING-HOST (needs win sidecar pins — prereq 2) | PENDING-HOST (needs darwin pins) |

## desktop-updates

| # | Scenario | Linux | Evidence | Windows | macOS |
|---|---|---|---|---|---|
| U1 | Feed newer → update-available event with version+notes | PASS | E6.1 + E7.3 e2e log | PENDING-HOST (feed artifact `windows-x86_64` mapped in 7.3, never built) | PENDING-HOST (`darwin-*` mapped, never built) |
| U2 | Up to date → manual check reports so | PASS | E6.1 up-to-date dialog png + E7.3 log | PENDING-HOST | PENDING-HOST |
| U3 | Download reports progress events | PASS | E6.2 (97 monotonic events) + E7.3 (96 events, real AppImage) | PENDING-HOST | PENDING-HOST |
| U4 | Download fails → update-error, app usable | PASS | E6.2 broken-download run | PENDING-HOST | PENDING-HOST |
| U5 | Forged bundle refused (signature verify) | PASS | E6.2 (plugin rejected tampered artifact) + E5.3/E6.1 fork-key verification | PENDING-HOST | PENDING-HOST |
| U6 | Apply update → restart into new version | PASS | E7.3 e2e (3.0.0 → confirm → install → restart → `envk v3.0.1`, binary cmp identical) | PENDING-HOST (nsis updater path never run) | PENDING-HOST (`.app.tar.gz` path never built — 7.3 fix) |

## Summary

32 scenario rows (S6 is macOS-only; S5's Linux column is the spec scenario).

- **Linux: 31 PASS, 1 N/A.** 3 scenarios fixed during this pass (S1/S2 sizing,
  S4 single instance, C3 error dialog — the latter was unchecked task 4.3);
  2 re-runs of cheap unproven rows (I2 outdated, S5 last-window-closed);
  the rest cite task reports 2.1–7.3. Two PASS carry divergence notes
  (B3 core daemon survives quit — TS parity; C2 no startup alive emit — TS
  parity).
- **Windows: 30 PENDING-HOST, 1 IMPL-NO-RUNTIME-PROOF (C6), 1 N/A (S6).**
- **macOS: 29 PENDING-HOST, 1 IMPL-NO-RUNTIME-PROOF (C6), 2 with IMPL-GAP
  (S5/S6 — dock reopen not implemented).**

## Visual Pass (Linux, task 8.2)

Reference UX: Electron 13.2.1 is not runnable on this host
(`node_modules/.bin/electron --version` → SIGTRAP under Node 24), so per the
brief's fallback the Chromium reference is local Chromium (playwright
chromium-1248) rendering the **same UI bundle** (`task-82-ref-*.png`) —
engine-identical to Electron's render — plus the UI's own stylesheets.
Sandboxed screens ran against a stub core-proc (fake state, no live data);
the live org screen ran against the user's daemon and is **mosaic-masked**
(ledger rule). Evidence `task-82-*.png` (gitignored workspace).

| # | Item | Observed | Verdict |
|---|---|---|---|
| V1 | Menu-bar chrome | Pre-fix: menu bar renders transparent, dark splash (#404040) shows through, theme-colored menu text unreadable (Yaru and Adwaita dark). Electron draws its own light menu bar regardless of GTK theme | **FIXED** — GTK CSS provider pinning light chrome (bg #f6f5f4, text #2e2e2e, disabled #9b9995, hover #dcdad7) on the main window's style context in `src-tauri/src/lib.rs` (window-scoped on purpose — screen-scoped would restyle every GTK app's menubar in the session). Before/after: `task-82-menubar-before/after.png`, Adwaita before: `task-82-menubar-adwaita-before.png`, re-verified window-scoped + packaged asset-origin path: `task-82-menubar-scoped.png` |
| V2 | Right-click context menu | Pre-fix: WebKitGTK browser menu (Back/Forward/Stop/Reload/Inspect Element) on right-click anywhere; Electron shows none | **FIXED** — `window.addEventListener("contextmenu", e => e.preventDefault())` in the isTauri block of `desktop_bridge.ts` (UI-only; the 19 `window.electron` call sites untouched). Before: `task-82-contextmenu-before.png`; after: `task-82-contextmenu-after.png` (right-clicked immediately before capture — nothing appears) |
| V3 | Keyboard copy/paste/select-all | Ctrl+A/Ctrl+C/Ctrl+V round-trip works in inputs (type→select→copy→delete→paste) on live org search field and stub device-name field; unaffected by the V2 fix | **DOCUMENTED** (verified, no fix needed) — `task-82-paste.png`, `task-82-paste-live.png` |
| V4 | Scrollbars | WebKitGTK honors the app's `::-webkit-scrollbar` styling: thin dark classic scrollbar, same as Chromium; no white GTK scrollbar, no overlay flicker | **DOCUMENTED** (matches) — `task-82-scrollbar.png` |
| V5 | Form controls | Checkbox (SET DEVICE PASSPHRASE) renders as white rounded square identical to Chromium; text inputs and orange CTA buttons match ref | **DOCUMENTED** (matches) — `task-82-devicesettings.png` vs `task-82-ref-C3-devicesettings.png` |
| V6 | Focus rings | Orange focus ring on focused input matches Chromium (locked-screen passphrase field) | **DOCUMENTED** (matches) — `task-82-locked.png` vs `task-82-ref-C5-locked.png` |
| V7 | Text selection color | WebKitGTK selection highlight is grey-blue; Chromium shows blue in inputs | **DOCUMENTED** — app sets no selection color; both clearly visible; a CSS override would be a Chromium-centric cosmetic hack |
| V8 | Font rendering/hinting | Same fonts/sizes/weights; sub-pixel hinting differences imperceptible at UI sizes (home screen pixel-comparable to Chromium ref) | **DOCUMENTED** — `task-82-menubar-after.png` vs `task-82-ref-C1-home.png` |
| V9 | user-select on labels | Ctrl+A selects page text (labels, info boxes) same as Chromium; no spurious selection on buttons | **DOCUMENTED** (matches) — `task-82-selection.png` |
| V10 | Window chrome | 10x10 utility window at (10,10) shows as a thin vertical line at the left screen edge (8.1 carry-forward); openbox title bar "envk" correct | **DOCUMENTED** — Xvfb/WM artifact present in every run incl. pre-8.2; not app code |
| V11 | Screen-by-screen render | login/select-account, create-org flow (Choose Your Host), device-lock, recover, device-settings, live org (masked): layout intact, no broken controls, menu bar readable on all | **DOCUMENTED** — `task-82-{menubar-after,createorg,locked,recover,devicesettings,org-masked}.png`, live menu: `task-82-org-menubar.png` |

## Known gaps for win/mac (beyond runtime proof)

1. **macOS dock reopen (S6)**: no `RunEvent::Reopen` handler; closing the last
   window on mac leaves no way to get the window back. Fix: `.build()` +
   `run(callback)` with a `#[cfg(target_os = "macos")]` Reopen arm that
   re-runs the window-builder code from `setup()`.
2. **Last-resort port kill (C5)**: `lsof` is unix-only; win/mac stale-core
   recovery depends on the HTTP `/stop` rung succeeding.
3. **Single instance (S4)**: Linux plugin fails open when no D-Bus session bus
   is reachable (observed on headless Xvfb; upstream behavior). Win/mac use
   kernel locks (CreateMutex/flock) — expected fine, unproven.
