pub mod core_proc;

use tauri::menu::{MenuBuilder, MenuItemBuilder};

pub fn run() {
    tauri::Builder::default()
        .plugin(tauri_plugin_shell::init())
        .setup(|app| {
            // App menu: version label (disabled) + update check, wired for real in task 6.1.
            let version_item = MenuItemBuilder::with_id("version", "v3.0.0")
                .enabled(false)
                .build(app)?;
            let check_updates_item =
                MenuItemBuilder::with_id("check-updates", "Check for Updates").build(app)?;
            let menu = MenuBuilder::new(app)
                .items(&[&version_item, &check_updates_item])
                .build()?;
            app.set_menu(menu)?;

            // Start the bundled core process at launch (spec: core-process start
            // on launch). Runs off the main thread because start_core blocks up
            // to 60 s; the UI's own preloader polls the same health endpoint.
            // Error dialog on failure is task 4.3 — log only for now.
            let handle = app.handle().clone();
            std::thread::spawn(move || {
                if let Err(err) = core_proc::start_core(&handle) {
                    eprintln!("[envk] core process failed to start: {err}");
                }
            });
            Ok(())
        })
        .on_page_load(|_webview, event| {
            println!("[envk] page load {:?} {}", event.event(), event.url());
        })
        .on_menu_event(|_app, event| {
            if event.id() == "check-updates" {
                // TODO(task 6.1): wire to the updater
                println!("[envk] menu: Check for Updates clicked — TODO(task 6.1)");
            }
        })
        .run(tauri::generate_context!())
        .expect("error while running envk");
}
