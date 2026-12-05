//! Updater check + feedback layer (task 6.1) and the user-confirmed
//! download/install flow (task 6.2). Plugin registration and config live in
//! `lib.rs` / `tauri.conf.json` (`plugins.updater`: the fork minisign pubkey —
//! keyId 5B0C12D37F8E6311, same keypair as the 5.5 artifact trust — and the
//! feed endpoint).
//!
//! Cadence mirrored from the TS `app_upgrades.ts`:
//! - `CHECK_INTERVAL = 10 * 60 * 1000` (app_upgrades.ts:27): check once
//!   immediately when the loop starts, then every interval
//!   (`runCheckUpgradesLoop`, app_upgrades.ts:62-78).
//! - Startup delay: the loop starts only after the UI has loaded
//!   (`main.ts:83` — `loadUi().then(() => runCheckUpgradesLoop())`), and only
//!   once (`loopInitialized` guard, app_upgrades.ts:31,65-68) — mirrored by
//!   `ensure_check_loop_started` on the first `PageLoadEvent::Finished`.
//! - Failures are logged, never surfaced (app_upgrades.ts:71-73), with
//!   `CHECK_UPGRADE_RETRIES = 3` immediate retries (app_upgrades.ts:29,134-140).
//!   Divergence: the TS 5 s per-attempt connection timeout
//!   (`CHECK_UPGRADE_TIMEOUT`, app_upgrades.ts:28) is not mirrored — the
//!   plugin's `UpdaterBuilder::timeout` would also cap the 6.2 download.
//!
//! Feed-parse + version-compare live inside the plugin's `Updater::check`
//! (fetch `latest.json`, semver `remote > current`, `None` when not newer) —
//! not separable from a running app, so they are covered by the local-feed
//! e2e verification (3.0.0 feed -> up to date; 99.0.0 feed -> event) rather
//! than a unit test.
//!
//! The configured endpoint
//! (`https://envk-releases.s3.amazonaws.com/desktop/latest.json`, design.md
//! decision 4) is still a PLACEHOLDER: the 7.3 publish wiring uploads the
//! feed to `s3://$ENVK_RELEASES_BUCKET/desktop/latest.json` (CI var +
//! secrets, `.github/workflows/desktop-release.yml` publish job), so when
//! the fork creates the bucket its name goes in the `ENVK_RELEASES_BUCKET`
//! var AND replaces `envk-releases` here. Until then every check fails with
//! `ReleaseNotFound`, logged only. Tests point the check at a local static
//! feed with `ENVK_UPDATER_FEED_URL` (the signature still verifies against
//! the embedded fork pubkey, so redirecting the feed cannot install anything
//! the fork did not sign).

use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::Mutex;
use std::time::Duration;

use serde_json::{json, Value};
use tauri::{AppHandle, Emitter};
use tauri_plugin_updater::{Update, Updater, UpdaterExt};

/// TS `CHECK_INTERVAL` (app_upgrades.ts:27) — 10 minutes.
pub const CHECK_INTERVAL: Duration = Duration::from_secs(10 * 60);

/// TS `CHECK_UPGRADE_RETRIES` (app_upgrades.ts:29).
const CHECK_UPGRADE_RETRIES: u32 = 3;

/// Test hook: override the feed endpoint (local static feed via
/// `python3 -m http.server`). Same escape-hatch pattern as 5.5's
/// `ENVK_RELEASES_BASE_URL`.
pub const FEED_URL_ENV: &str = "ENVK_UPDATER_FEED_URL";

/// Test hook: shorten the check cadence (seconds) in dev runs without
/// waiting out the 10-minute production interval.
pub const CHECK_INTERVAL_SECS_ENV: &str = "ENVK_UPDATER_CHECK_INTERVAL_SECS";

/// TS `loopInitialized` (app_upgrades.ts:31) — the loop may start only once.
static LOOP_STARTED: AtomicBool = AtomicBool::new(false);

/// TS `upgradeAvailable` (app_upgrades.ts:37): the `Update` stashed by the
/// last check that found a release, consumed by `download_and_install_upgrades`.
/// 6.1 concern 1 resolution — **stash** rather than re-check: TS parity (TS
/// `downloadAndInstallUpgrade` uses the stashed `upgradeAvailable` and throws
/// "No client upgrade is available" when there is none, app_upgrades.ts:276-287)
/// and the user confirms exactly the version the check announced. `Update` is
/// `Send + Sync` (it implements tauri's `Resource`), so a static Mutex works.
static PENDING_UPDATE: Mutex<Option<Update>> = Mutex::new(None);

/// TS `desktopVersionDownloaded` (app_upgrades.ts:33) — set after a successful
/// download+install, logged by `restart_with_latest_version` (TS :338-340).
static DOWNLOADED_VERSION: Mutex<Option<String>> = Mutex::new(None);

/// Production `stop` flag: the loop thread runs until the process exits
/// (the TS `stopCheckUpgradesLoop` on before-quit, main.ts:104, has no
/// effect a dead process doesn't already have).
static NEVER_STOPPED: AtomicBool = AtomicBool::new(false);

fn feed_url_override() -> Option<String> {
    std::env::var(FEED_URL_ENV).ok().filter(|s| !s.is_empty())
}

fn check_interval() -> Duration {
    std::env::var(CHECK_INTERVAL_SECS_ENV)
        .ok()
        .and_then(|s| s.parse::<u64>().ok())
        .map(Duration::from_secs)
        .unwrap_or(CHECK_INTERVAL)
}

/// `AvailableClientUpgrade.desktop` shape (`core/src/types/electron.ts`, same
/// as the 3.3 emit-test sample). Only `desktop` is filled: the TS stopped
/// offering independent CLI/envkey-source upgrades once both ship with the
/// desktop bundle (app_upgrades.ts:239-266). `notes` is the TS
/// version->note map (`R.fromPairs` over missed versions, app_upgrades.ts:228-234)
/// — the Tauri feed carries one `notes` string for the release, keyed here
/// by the announced version; `{}` when the feed has none (TS `Record`, never
/// undefined).
fn upgrade_available_payload(current: &str, next: &str, notes: Option<&str>) -> Value {
    json!({
        "desktop": {
            "currentVersion": current,
            "nextVersion": next,
            "notes": notes.map(|n| json!({ next: n })).unwrap_or_else(|| json!({})),
        }
    })
}

fn build_updater(app: &AppHandle) -> Result<Updater, String> {
    let mut builder = app.updater_builder();
    if let Some(url) = feed_url_override() {
        builder = builder
            .endpoints(vec![url
                .parse()
                .map_err(|err| format!("invalid {FEED_URL_ENV}: {err}"))?])
            .map_err(|err| err.to_string())?;
    }
    builder.build().map_err(|err| err.to_string())
}

/// TS `showErrorReportDialogSync` precedent (rfd, bridge.rs) for the
/// `dialog.showMessageBox({title: "EnvKey", message: "EnvKey is up to
/// date."})` at app_upgrades.ts:188-194. Caller must be off the main thread
/// (GTK, see bridge.rs).
fn show_up_to_date_dialog() {
    rfd::MessageDialog::new()
        .set_title("envk")
        .set_level(rfd::MessageLevel::Info)
        .set_description("envk is up to date.")
        .show();
}

/// One check + feedback, mirroring TS `checkUpgrade(fromContextMenu)`
/// (app_upgrades.ts:96-274) for the desktop component: available -> emit
/// `upgrade-available` to the main window (the 3.3 UI handler); up to date +
/// user-initiated (`from_menu`, the TS `fromContextMenu`) -> info dialog;
/// up to date + periodic -> silent. Errors retried then logged, never
/// surfaced. Blocking (HTTP + optional dialog) — call off the main thread.
pub fn check_and_report(app: &AppHandle, from_menu: bool) {
    let updater = match build_updater(app) {
        Ok(updater) => updater,
        Err(err) => {
            eprintln!("[envk] checkUpdate failed: {err}");
            return;
        }
    };

    let mut retries = 0;
    let result = loop {
        match tauri::async_runtime::block_on(updater.check()) {
            Err(err) if retries < CHECK_UPGRADE_RETRIES => {
                retries += 1;
                eprintln!("[envk] checkUpdate failed, retry {retries}: {err}");
            }
            other => break other,
        }
    };

    match result {
        Ok(Some(update)) => {
            println!(
                "[envk] finished checking updates: hasDesktopUpgrade=true ({} -> {})",
                update.current_version, update.version
            );
            // stash for download_and_install_upgrades (TS `upgradeAvailable`,
            // app_upgrades.ts:228-268 — set on every check that finds a release)
            *PENDING_UPDATE.lock().unwrap() = Some(update.clone());
            let payload = upgrade_available_payload(
                &update.current_version,
                &update.version,
                update.body.as_deref(),
            );
            println!("[envk] client upgrade available");
            if let Err(err) = app.emit_to("main", "upgrade-available", payload) {
                eprintln!("[envk] failed to emit upgrade-available: {err}");
            }
        }
        Ok(None) => {
            println!("[envk] finished checking updates: up to date");
            if from_menu {
                show_up_to_date_dialog();
            }
        }
        Err(err) => eprintln!("[envk] checkUpdate failed: {err}"),
    }
}

/// Menu "Check for Updates" (TS main.ts:197 `click: () => checkUpgrade(true)`).
/// The check is blocking HTTP and menu events run on the main thread (which
/// rfd dialogs also must not block) — run it on a worker thread.
pub fn check_from_menu(app: AppHandle) {
    std::thread::spawn(move || check_and_report(&app, true));
}

/// TS `runCheckUpgradesLoop` (app_upgrades.ts:62-78): immediate check, then
/// one per interval, started once after the UI loaded. Injectable interval
/// via `ENVK_UPDATER_CHECK_INTERVAL_SECS` so a dev run can show the cadence
/// without waiting 10 minutes.
pub fn ensure_check_loop_started(app: AppHandle) {
    if LOOP_STARTED.swap(true, Ordering::SeqCst) {
        println!("[envk] app update loop already initialized; refusing to start again.");
        return;
    }
    println!("[envk] init updates loop");
    let interval = check_interval();
    std::thread::spawn(move || {
        run_check_loop(interval, &NEVER_STOPPED, || check_and_report(&app, false))
    });
    println!("[envk] app update loop initialized");
}

/// The cadence itself, split out (with injectable interval + stop flag) so it
/// is unit-testable without a running app. TS parity: first check immediate,
/// then one per `interval` (`setInterval`); `stop` mirrors
/// `stopCheckUpgradesLoop` (checked between checks, like clearInterval).
fn run_check_loop(interval: Duration, stop: &AtomicBool, mut check: impl FnMut()) {
    while !stop.load(Ordering::Relaxed) {
        check();
        std::thread::sleep(interval);
    }
}

// ------------------------------------------------- download/install (task 6.2)

/// `ClientUpgradeProgress` shape (core/src/types/electron.ts, same as the 3.3
/// emit-test sample): `{downloadedBytes,totalBytes}`. Unknown content-length
/// maps to 0 — the UI treats `totalBytes: 0` as "no progress yet".
fn upgrade_progress_payload(downloaded: u64, total: Option<u64>) -> Value {
    json!({ "downloadedBytes": downloaded, "totalBytes": total.unwrap_or(0) })
}

/// The brief's user confirmation before the download starts. rfd precedent
/// (bridge.rs); button text from the TS upgrade-available modal ("Upgrade" /
/// "Not Now", client_upgrades_available.tsx:122-136). Blocking (GTK) — call
/// off the main thread.
fn confirm_install_dialog(version: &str) -> bool {
    rfd::MessageDialog::new()
        .set_title("envk")
        .set_level(rfd::MessageLevel::Info)
        .set_description(format!("Update {version} available — install?"))
        .set_buttons(rfd::MessageButtons::OkCancelCustom(
            "Upgrade".to_string(),
            "Not Now".to_string(),
        ))
        .show()
        == rfd::MessageDialogResult::Custom("Upgrade".to_string())
}

/// TS `downloadAndInstallUpgrade` (app_upgrades.ts:276-335), desktop component
/// only (the TS cli/envkeysource branches are dead — both ship with the
/// bundle, :239-266). The shim invokes this as `download_and_install_upgrades`
/// (desktop_bridge.ts). Flow: stashed update (else the TS "No client upgrade
/// is available" error) → rfd confirm → download with `upgrade-progress`
/// events (3.3 path; the plugin verifies the fork-key signature at download
/// time) → install (rewrites the executable in place) → `upgrade-complete`;
/// any failure → `upgrade-error` (TS :323-331). The invoke resolves either
/// way after the confirm — the events are the contract (the UI `fire()`s it).
///
/// Divergences (documented): TS stops the check loop during the download and
/// restarts it on error (:289, :326-329); our loop has no stop path (6.1) and
/// is harmless — the UI hides the banner once started (`startedUpgrade`,
/// root.tsx:464-466) and a successful run restarts the process anyway. The TS
/// post-error `checkUpgrade()` is left to the running loop.
#[tauri::command]
pub async fn download_and_install_upgrades(app: AppHandle) -> Result<(), String> {
    let update = PENDING_UPDATE
        .lock()
        .unwrap()
        .clone()
        .ok_or_else(|| "No client upgrade is available".to_string())?;

    let version = update.version.clone();
    let confirmed = tauri::async_runtime::spawn_blocking(move || confirm_install_dialog(&version))
        .await
        .map_err(|err| err.to_string())?;
    if !confirmed {
        println!("[envk] upgrade install declined");
        return Ok(());
    }

    // TS `download-progress` parity (app_upgrades.ts:50-57): cumulative bytes.
    // Throttled to ~1% steps — the plugin calls per stream chunk (tens of
    // thousands of webview events for a 268 MB debug binary); electron-updater
    // emits ~1/s.
    let mut downloaded: u64 = 0;
    let mut last_emit: u64 = 0;
    let download = update
        .download(
            |chunk, total| {
                downloaded += chunk as u64;
                if downloaded - last_emit >= (total.unwrap_or(0) / 100).max(1) || total.is_none() {
                    last_emit = downloaded;
                    let payload = upgrade_progress_payload(downloaded, total);
                    if let Err(err) = app.emit_to("main", "upgrade-progress", payload) {
                        eprintln!("[envk] failed to emit upgrade-progress: {err}");
                    }
                }
            },
            || {},
        )
        .await
        .map_err(|err| err.to_string());

    // `install` re-verifies the bytes against the fork key, then replaces the
    // running executable (Linux in-place AppImage-style rewrite; plugin docs:
    // relaunch to run the new version).
    let result = download.and_then(|bytes| update.install(bytes).map_err(|err| err.to_string()));

    match result {
        Ok(()) => {
            println!("[envk] autoUpdater downloaded ok");
            *DOWNLOADED_VERSION.lock().unwrap() = Some(update.version.clone());
            println!("[envk] Sending upgrade-complete to webContents");
            if let Err(err) = app.emit_to("main", "upgrade-complete", ()) {
                eprintln!("[envk] failed to emit upgrade-complete: {err}");
            }
        }
        Err(err) => {
            eprintln!("[envk] autoUpdater download failed: {err}");
            println!("[envk] Sending upgrade-error to webContents");
            if let Err(err) = app.emit_to("main", "upgrade-error", ()) {
                eprintln!("[envk] failed to emit upgrade-error: {err}");
            }
        }
    }
    Ok(())
}

/// TS `restartWithLatestVersion` (app_upgrades.ts:337-348):
/// `autoUpdater.quitAndInstall(true, true)` — quit and relaunch into the new
/// version. The install already happened; the plugin's Linux equivalent is
/// `AppHandle::restart()` (spawns the — now replaced — executable again and
/// exits, tauri-2.13 process.rs:74). Sync command → main thread → restart()'s
/// documented main-thread path. The core daemon is a separate process that the
/// next start re-adopts (core_proc), so nothing is orphaned by the exit.
#[tauri::command]
pub fn restart_with_latest_version(app: AppHandle) {
    let version = DOWNLOADED_VERSION.lock().unwrap().clone();
    println!("[envk] Restarting with new version (versionDownloaded: {version:?})");
    app.restart()
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::sync::atomic::AtomicUsize;

    #[test]
    fn upgrade_available_payload_matches_ts_shape() {
        let v = upgrade_available_payload("3.0.0", "99.0.0", Some("notes text"));
        assert_eq!(v["desktop"]["currentVersion"], "3.0.0");
        assert_eq!(v["desktop"]["nextVersion"], "99.0.0");
        assert_eq!(v["desktop"]["notes"]["99.0.0"], "notes text");
        // no feed notes -> empty Record, and no cli/envkeysource keys
        let v = upgrade_available_payload("3.0.0", "99.0.0", None);
        assert_eq!(v["desktop"]["notes"], json!({}));
        assert_eq!(v.as_object().unwrap().len(), 1);
    }

    #[test]
    fn check_loop_checks_immediately_then_per_interval() {
        // injectable interval: 20 ms ticks; stop after 3 checks
        let count = AtomicUsize::new(0);
        let stop = AtomicBool::new(false);
        run_check_loop(Duration::from_millis(20), &stop, || {
            if count.fetch_add(1, Ordering::SeqCst) >= 2 {
                stop.store(true, Ordering::Relaxed);
            }
        });
        assert_eq!(count.load(Ordering::SeqCst), 3);
    }

    #[test]
    fn feed_url_override_reads_env() {
        std::env::set_var(FEED_URL_ENV, "");
        assert_eq!(feed_url_override(), None);
        std::env::set_var(FEED_URL_ENV, "http://127.0.0.1:8099/latest.json");
        assert_eq!(
            feed_url_override().as_deref(),
            Some("http://127.0.0.1:8099/latest.json")
        );
        std::env::remove_var(FEED_URL_ENV);
    }

    #[test]
    fn upgrade_progress_payload_matches_ts_shape() {
        assert_eq!(
            upgrade_progress_payload(1_048_576, Some(4_194_304)),
            json!({ "downloadedBytes": 1_048_576, "totalBytes": 4_194_304 })
        );
        // unknown content-length -> 0 (UI: no progress yet)
        assert_eq!(
            upgrade_progress_payload(10, None),
            json!({ "downloadedBytes": 10, "totalBytes": 0 })
        );
    }
}
