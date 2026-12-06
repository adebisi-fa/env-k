# Follow-ups — migrate-desktop-to-tauri

Harvested from the final whole-branch review (5ab9a41..5b8c9af, verdict: merge-ready) and the SDD ledger's parked minors. Full triage rationale lives in the archived ledger (`.superpowers/sdd/tasks/progress.md`); wontfix rulings are recorded there.

## Hard gates before first macOS release

- [ ] Dock-reopen: add `RunEvent::Reopen` handler (checklist S5/S6, Known gap 1 has fix sketch)
- [ ] T7.2 CI items before darwin pins go strict: scrape notarytool submission UUID from build log instead of `submissions[0]` (race); trim notarytool history dump to the failing entry (name leak on public repos); APPLE_CERTIFICATE-without-password sub-case; spctl decision-table row
- [ ] Generate full icon set: `npx tauri icon` (currently 64x64 only — blurry installer icons)
- [ ] Prove mac `.app.tar.gz` updater artifact emission on a real mac runner (bundler-source-correct, build-unproven)

## When the fork sidecar mirror exists

- [ ] Fix or delete docker example fail-open: `public/examples/integration/tools-and-platforms/docker/cli/install.sh:98-104` skips signature verification when minisign is absent + embeds the upstream key (contradicts fork fail-closed policy; dead upstream URL is the only thing neutralizing it today)
- [ ] Heroku buildpack: dead upstream URL + upstream key (it does verify strictly — just points at the dead bucket)
- [ ] Add darwin/windows sidecar sha256 pins to `scripts/release/fetch_sidecars.sh` (linux_amd64 only today; everything else fails closed)
- [ ] `scripts/` `find -print -quit` GNU-only usage (fails closed on darwin via `set -e`)

## When win/mac hosts exist

- [ ] Runtime proof of mac/win UA setters (WKWebView `customUserAgent`, WebView2 `SetUserAgent`) — checklist C6, prereq 6
- [ ] Port-kill equivalent for win/mac (unix `lsof` today — checklist Known gap 2)

## Small cleanups (batch with next touch of the named file)

- [ ] `src-tauri/src/lib.rs:155` — remove leftover spike `on_page_load` println
- [ ] `src-tauri/src/bridge.rs` — `process_group` on spawned core proc (zombie child edge); add when touching the file
- [ ] `core_proc_http` — `redirect(Policy::none())` hardening (ua_auth.rs)
- [ ] Desktop log: rotation not ported (unbounded growth) + not included in CLI `report-error` uploads (needs a log-dir decision)
- [ ] `scripts/release/make_update_feed.sh` — die on platform-key collision before msi/rpm targets ever ship (latent overwrite + `signed_count` over-report)
- [ ] `updater.rs` — `DOWNLOADED_VERSION` guard in `restart_with_latest_version` if a JS API is ever exposed
- [ ] `cli_install.rs` — `es` alias targets plain name even when install landed `-v2` (link skipped, never dangling); pid-scoped temp name (concurrent-instance collision = confusing error, not corruption)
- [ ] `public/app/package.json` — drop now-unused `@stripe/*` deps at next dep pass
- [ ] `root.tsx:32` — 6-level relative import of `tauri.conf.json` couples UI build to repo layout + comment-free JSON; alias if the UI build moves
