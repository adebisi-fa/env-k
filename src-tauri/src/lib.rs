pub mod bridge;
pub mod cli_install;
pub mod core_proc;
pub mod ua_auth;
pub mod updater;
pub mod version;

use tauri::menu::{MenuBuilder, MenuItemBuilder};
use tauri::utils::config::Color;
use tauri::{Manager, WebviewUrl, WebviewWindowBuilder};

pub fn run() {
    tauri::Builder::default()
        .plugin(tauri_plugin_shell::init())
        // config from tauri.conf.json plugins.updater (fork pubkey + feed)
        .plugin(tauri_plugin_updater::Builder::new().build())
        .manage(ua_auth::AppState::default())
        .setup(|app| {
            // startup version line — the log evidence for "restarted into the
            // new version" (6.2 e2e)
            println!("[envk] envk v{}", app.package_info().version);
            // App menu: version label (disabled) + update check (wired in 6.1).
            // Label from package_info so a restarted-into update shows its own
            // version instead of the build-time literal.
            let version_item = MenuItemBuilder::with_id(
                "version",
                format!("v{}", app.package_info().version),
            )
            .enabled(false)
            .build(app)?;
            let check_updates_item =
                MenuItemBuilder::with_id("check-updates", "Check for Updates").build(app)?;
            let menu = MenuBuilder::new(app)
                .items(&[&version_item, &check_updates_item])
                .build()?;
            app.set_menu(menu)?;

            // The window lives here (not tauri.conf.json) since the 2.4 stub
            // needed an init script; the stub is gone (task 3.2 — the bridge
            // is now the UI-side `window.electron` shim in the bundle), the
            // builder stays for the geometry. Properties mirror the old config.
            WebviewWindowBuilder::new(app, "main", WebviewUrl::default())
                .title("envk")
                .inner_size(1400.0, 800.0)
                .min_inner_size(850.0, 650.0)
                .center()
                .background_color(Color(0x40, 0x40, 0x40, 255))
                .build()?;

            // 5.4: background CLI install check. TS trigger timing:
            // startup.ts:11 fires installMissingOrOutdatedCliTools()
            // unawaited right after createWindow (main.ts:77) and before
            // startCore — mirrored here: window built above, this thread
            // starts before the core thread, and neither the paint nor the
            // core start waits on it.
            let install_app = app.handle().clone();
            std::thread::spawn(move || cli_install::startup_install_check(&install_app));

            // Start the bundled core process at launch (spec: core-process start
            // on launch), then attach the UA-authenticated reload (task 2.4).
            // Runs off the main thread because start_core blocks up to 60 s;
            // the UI's own preloader covers the gap with the splash.
            // Error dialog on failure is task 4.3 — log only for now.
            let handle = app.handle().clone();
            std::thread::spawn(move || match core_proc::start_core(&handle) {
                Ok(_) => {
                    // TS startCore ends by starting checkAliveLoop (task 4.1).
                    core_proc::spawn_monitor(handle.clone());
                    if let Err(err) = ua_auth::attach_user_agent(&handle) {
                        eprintln!("[envk] could not attach UA-authenticated user agent: {err}");
                    }
                }
                Err(err) => eprintln!("[envk] core process failed to start: {err}"),
            });

            // Task 3.1 dialog smoke hook (debug builds only): opens each
            // dialog in turn, results printed to stdout. See task report.
            #[cfg(debug_assertions)]
            if std::env::var_os("ENVK_BRIDGE_SMOKE").is_some() {
                std::thread::spawn(bridge::smoke_dialogs);
            }
            Ok(())
        })
        .on_page_load(|webview, event| {
            println!("[envk] page load {:?} {}", event.event(), event.url());
            // TS main.ts:83 — the update check loop starts after the UI
            // loads (loadUi().then(...)), once (updater::LOOP_STARTED).
            if event.event() == tauri::webview::PageLoadEvent::Finished {
                updater::ensure_check_loop_started(webview.app_handle().clone());
            }
        })
        .on_menu_event(|app, event| {
            if event.id() == "check-updates" {
                updater::check_from_menu(app.clone());
            }
        })
        .invoke_handler(tauri::generate_handler![
            ua_auth::core_proc_http,
            bridge::choose_file_path,
            bridge::choose_file,
            bridge::choose_dir,
            bridge::quit,
            bridge::ui_logger,
            bridge::report_error,
            bridge::report_error_dialog,
            // 6.2: user-confirmed updater download/install + restart (the shim's
            // downloadAndInstallUpgrades / restartWithLatestVersion)
            updater::download_and_install_upgrades,
            updater::restart_with_latest_version,
            // dev-only emit-test command (task 3.3); generate_handler! parses
            // per-entry outer attrs onto the dispatch arm, so the command is
            // absent from release builds entirely.
            #[cfg(debug_assertions)]
            bridge::emit_test_events,
        ])
        .run(tauri::generate_context!())
        .expect("error while running envk");
}
