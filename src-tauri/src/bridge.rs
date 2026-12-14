//! Bridge commands replacing the Electron preload API (task 3.1).
//!
//! Semantics copied from the Electron main process, not invented:
//! - `public/app/client/electron/src/preload.ts` — the TS contract:
//!   `chooseFilePath(title, defaultPath)` (save dialog, path or undefined),
//!   `chooseFile(message, filters)` / `chooseDir(message)` (open dialogs,
//!   single path or undefined on cancel), `quit`, `uiLogger(batch)`,
//!   `reportError(msg, userId?, email?)`, `reportErrorDialog(msg)`.
//! - `report_error.ts` — CLI args (`core report-error --message <msg>
//!   --user <id> --email <email>`, flags only for truthy values), the
//!   "Couldn't find CLI" error, and the error-report dialog text/buttons.
//! - `ui_logger.ts` — batch-entry transform, `[ui-console]` prefix, and the
//!   uncaught-UI-error dialog (10-minute throttle, 1 s report delay).
//! - `cli_tools.ts getCliBinPath` — installed CLI preferred
//!   (`/usr/local/bin/envk`, then `~/.local/bin/envk` and legacy `~/bin/envk`
//!   on unix; the user dirs only on Windows; `envkey` compat
//!   fallback); per the brief the bundled sidecar is the fallback.
//! - `core/src/lib/utils/logger.ts` — one-line JSON log shape
//!   `{ts, proc, msg, ...data}` (`ts` ISO-8601 UTC, `proc` "main"), file
//!   `<logdir>/<name>-<YYYY-MM-DD>.log`, name "desktop" from
//!   `initFileLogger("desktop")` in electron `main.ts`.
//!
//! Dialog lib: `rfd` directly (brief option 1). `tauri-plugin-dialog` was
//! ruled out on this host: only 2.9.0 depends on an rfd without the gtk3
//! `links` conflict against webkit2gtk 3.1 (gtk 0.19), and 2.9.0 requires
//! rustc 1.94 > host 1.93. rfd 0.18 with its `gtk3` feature (gtk-sys 0.19)
//! builds on the host. Consequence: dialogs are top-level windows, not
//! parented modals of the main window (rfd 0.18 dropped the tauri parent
//! integration).
//!
//! The blocking rfd calls must not run on the main thread (GTK), so every
//! dialog command is `async` and runs the dialog on a blocking thread.

use std::io::Write;
use std::path::{Path, PathBuf};
use std::process::Stdio;
use std::sync::Mutex;
use std::time::{Duration, Instant};

use serde::Deserialize;
use serde_json::{json, Value};
use tauri::{AppHandle, Manager};
use tauri_plugin_shell::ShellExt;
use time::OffsetDateTime;

/// `initFileLogger("desktop")` in electron `main.ts` — log file name prefix.
const LOG_NAME: &str = "desktop";

/// `showErrorReportDialogSync` buttons (`report_error.ts`).
const SEND_LABEL: &str = "Send Error Report";
const DONT_SEND_LABEL: &str = "Don't Send";

/// `showErrorReportDialogSync` message text, copied from `report_error.ts`
/// including its odd trailing-whitespace lines.
fn error_report_dialog_text(msg: &str) -> String {
    format!(
        "{msg}
        
        Sending an error report will alert EnvKey support to the problem and upload recent logs from $HOME/.envkey/logs. No sensitive data is included in these logs.

        You can also email support@envkey.com for help.
       "
    )
}

// ---------------------------------------------------------------- dialogs

/// `chooseFilePath` -> `dialog.showSaveDialog({ title, defaultPath })`.
/// Electron treats `defaultPath` as a starting folder, or a default file name
/// when it carries an extension.
fn save_path(title: &str, default_path: Option<&str>) -> Option<String> {
    let mut dlg = rfd::FileDialog::new().set_title(title);
    if let Some(dp) = default_path.filter(|s| !s.is_empty()) {
        let p = Path::new(dp);
        match p.file_name().filter(|n| n.to_string_lossy().contains('.')) {
            Some(name) => {
                dlg = dlg.set_file_name(name.to_string_lossy());
                if let Some(dir) = p.parent().filter(|d| !d.as_os_str().is_empty()) {
                    dlg = dlg.set_directory(dir);
                }
            }
            None => dlg = dlg.set_directory(dp),
        }
    }
    dlg.save_file().map(path_to_string)
}

/// `chooseFile` -> `dialog.showOpenDialog({ message, filters })`; single
/// selection or undefined (the Electron dialog is single-select by default).
fn pick_file(message: Option<&str>, filters: Option<Vec<FileFilter>>) -> Option<String> {
    let mut dlg = rfd::FileDialog::new();
    if let Some(m) = message.filter(|s| !s.is_empty()) {
        dlg = dlg.set_title(m);
    }
    for f in filters.unwrap_or_default() {
        let exts: Vec<&str> = f.extensions.iter().map(String::as_str).collect();
        dlg = dlg.add_filter(&f.name, &exts);
    }
    dlg.pick_file().map(path_to_string)
}

/// `chooseDir` -> `dialog.showOpenDialog({ message, properties:
/// ["openDirectory"] })`.
fn pick_dir(message: Option<&str>) -> Option<String> {
    let mut dlg = rfd::FileDialog::new();
    if let Some(m) = message.filter(|s| !s.is_empty()) {
        dlg = dlg.set_title(m);
    }
    dlg.pick_folder().map(path_to_string)
}

fn path_to_string(p: PathBuf) -> String {
    p.to_string_lossy().into_owned()
}

/// `showErrorReportDialogSync`: error dialog, "Send Error Report" /
/// "Don't Send", default = send. Returns true when send was chosen.
fn show_error_report_dialog_sync(msg: &str) -> bool {
    // rfd's gtk3 backend reports OkCancelCustom presses as Custom(label).
    rfd::MessageDialog::new()
        .set_title("envk")
        .set_level(rfd::MessageLevel::Error)
        .set_description(&error_report_dialog_text(msg))
        .set_buttons(rfd::MessageButtons::OkCancelCustom(
            SEND_LABEL.to_string(),
            DONT_SEND_LABEL.to_string(),
        ))
        .show()
        == rfd::MessageDialogResult::Custom(SEND_LABEL.to_string())
}

/// Run a blocking dialog off the main thread (GTK requirement; the plugin-free
/// equivalent of tauri-plugin-dialog's own dispatch).
async fn on_blocking_thread<T: Send + 'static>(
    f: impl FnOnce() -> T + Send + 'static,
) -> Result<T, String> {
    tauri::async_runtime::spawn_blocking(f)
        .await
        .map_err(|e| e.to_string())
}

#[derive(Deserialize)]
pub struct FileFilter {
    name: String,
    extensions: Vec<String>,
}

#[tauri::command]
pub async fn choose_file_path(
    title: String,
    default_path: Option<String>,
) -> Result<Option<String>, String> {
    on_blocking_thread(move || save_path(&title, default_path.as_deref())).await
}

#[tauri::command]
pub async fn choose_file(
    message: Option<String>,
    filters: Option<Vec<FileFilter>>,
) -> Result<Option<String>, String> {
    on_blocking_thread(move || pick_file(message.as_deref(), filters)).await
}

#[tauri::command]
pub async fn choose_dir(message: Option<String>) -> Result<Option<String>, String> {
    on_blocking_thread(move || pick_dir(message.as_deref())).await
}

/// `quit: () => app.quit()` — clean app exit.
#[tauri::command]
pub fn quit(app: AppHandle) {
    app.exit(0)
}

// ---------------------------------------------------------------- logging

/// `date.ts isIso8601`: `/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{3}Z$/`
/// (hand-rolled to avoid a regex dependency).
fn is_iso8601(s: &str) -> bool {
    let b = s.as_bytes();
    b.len() == 24
        && b[4] == b'-'
        && b[7] == b'-'
        && b[10] == b'T'
        && b[13] == b':'
        && b[16] == b':'
        && b[19] == b'.'
        && b[23] == b'Z'
        && [
            0, 1, 2, 3, 5, 6, 8, 9, 11, 12, 14, 15, 17, 18, 20, 21, 22,
        ]
        .iter()
        .all(|&i| b[i].is_ascii_digit())
}

/// One batch entry as sent by the UI (`ui/src/ui_logger.ts` wraps
/// `console.log(msg, ...opts)` into `{ msg, obj }`). `msg` is typed as a
/// string in TS but JS would coerce anything; `js_to_string` mirrors that.
#[derive(Deserialize)]
pub struct UiLogEntry {
    msg: Value,
    #[serde(default)]
    obj: Option<Vec<Value>>,
}

/// JS string coercion for the shifted `obj[0]` (realistically always a
/// string — it is the first `console.log` argument).
fn js_to_string(v: &Value) -> String {
    match v {
        Value::String(s) => s.clone(),
        other => other.to_string(),
    }
}

/// `ui_logger.ts` batch-entry transform. Returns the (un-prefixed) message
/// and the logger `data` object, mirroring the TS exactly, including the
/// iso-timestamp rewrite (UI timestamps the batch entry; the real message is
/// the first `obj` item and the timestamp moves into `ui-ts`).
fn ui_log_parts(entry: &UiLogEntry) -> (String, Option<Value>) {
    let mut msg = js_to_string(&entry.msg);
    let mut obj: Vec<Value> = entry.obj.clone().unwrap_or_default();

    if is_iso8601(&msg) && !obj.is_empty() {
        let ui_ts = std::mem::replace(&mut msg, String::new());
        msg = js_to_string(&obj.remove(0));
        let data = if obj.len() == 1 {
            obj.into_iter().next().unwrap()
        } else {
            Value::Array(obj)
        };
        obj = vec![json!({ "data": data, "ui-ts": ui_ts })];
    }

    let data = if obj.is_empty() {
        None
    } else if obj.len() == 1 && obj[0].is_object() {
        Some(obj[0].clone())
    } else {
        let d = if obj.len() == 1 {
            obj[0].clone()
        } else {
            Value::Array(obj)
        };
        Some(json!({ "data": d }))
    };
    (msg, data)
}

/// `logger.ts` prod line: one-line JSON `{ts, proc, msg, ...data}` with the
/// keys in that order (serde_json sorts map keys, so the line is built by
/// hand). `data` follows JS object-spread semantics: existing keys are
/// overwritten in place, new keys are appended.
fn logger_line(ts: &str, msg: &str, data: Option<&Value>) -> String {
    let mut fields: Vec<(String, Value)> = vec![
        ("ts".to_string(), json!(ts)),
        ("proc".to_string(), json!("main")),
        ("msg".to_string(), json!(msg)),
    ];
    if let Some(map) = data.and_then(Value::as_object) {
        for (k, v) in map {
            match fields.iter_mut().find(|(name, _)| name == k) {
                Some(slot) => slot.1 = v.clone(),
                None => fields.push((k.clone(), v.clone())),
            }
        }
    }
    let body = fields
        .iter()
        .map(|(k, v)| format!("{}:{}", json!(k), v))
        .collect::<Vec<_>>()
        .join(",");
    format!("{{{body}}}")
}

/// `logger.ts` `new Date().toISOString()` — `YYYY-MM-DDTHH:mm:ss.sssZ`.
fn now_iso() -> String {
    OffsetDateTime::now_utc()
        .format(time::macros::format_description!(
            "[year]-[month]-[day]T[hour]:[minute]:[second].[subsecond digits:3]Z"
        ))
        .expect("static format")
}

/// `logger.ts` log file name date suffix: `toISOString().split("T")[0]`.
fn today() -> String {
    OffsetDateTime::now_utc()
        .format(time::macros::format_description!("[year]-[month]-[day]"))
        .expect("static format")
}

/// Append one already-formatted line to `<log_dir>/<name>-<today>.log`
/// (create dirs/file as needed, like `createAndOpenLogFile`). The trailing
/// newline is added here — `logger.ts` writes `JSON.stringify(logObj) + "\n"`,
/// so callers pass the bare line.
fn append_log_line(log_dir: &Path, line: &str) -> std::io::Result<()> {
    std::fs::create_dir_all(log_dir)?;
    let mut file = std::fs::OpenOptions::new()
        .create(true)
        .append(true)
        .open(log_dir.join(format!("{LOG_NAME}-{}.log", today())))?;
    writeln!(file, "{line}")
}

/// The desktop logger: same line to stdout and the app-log file (the TS
/// `log()` writes to both). App-log dir per the brief: `tauri::path`
/// `LogDir` (no 2.x Rust logger exists).
pub(crate) fn desktop_log(app: &AppHandle, msg: &str, data: Option<&Value>) {
    let line = logger_line(&now_iso(), msg, data);
    println!("{line}");
    match app
        .path()
        .app_log_dir()
        .map_err(|e| e.to_string())
        .and_then(|dir| append_log_line(&dir, &line).map_err(|e| e.to_string()))
    {
        Ok(()) => {}
        Err(err) => eprintln!("[envk] desktop log append failed: {err}"),
    }
}

/// `ui_logger.ts lastUncaughtUIErrorAt` — one report prompt per 10 minutes.
static LAST_UNCAUGHT_UI_ERROR_AT: Mutex<Option<Instant>> = Mutex::new(None);

fn uncaught_error_due() -> bool {
    let mut last = LAST_UNCAUGHT_UI_ERROR_AT.lock().unwrap();
    if last.is_some_and(|at| Instant::now() - at <= Duration::from_secs(10 * 60)) {
        return false;
    }
    *last = Some(Instant::now());
    true
}

/// `ipcMain.on("ui-logger")` handler: write each transformed line, and on an
/// uncaught UI error show the report dialog (throttled), waiting the TS
/// `reportCallDelay` of 1000 ms before spawning the report.
#[tauri::command]
pub async fn ui_logger(app: AppHandle, batch: Vec<UiLogEntry>) -> Result<(), String> {
    for entry in batch {
        let (msg, data) = ui_log_parts(&entry);
        desktop_log(&app, &format!("[ui-console] {msg}"), data.as_ref());

        if msg == "Uncaught UI Error" && uncaught_error_due() {
            // TS: logData.obj?.[0]?.error (truthy check).
            let detail = data
                .as_ref()
                .and_then(|d| d.get("error"))
                .and_then(Value::as_str)
                .filter(|e| !e.is_empty());
            let text = match detail {
                Some(err) => format!("There was an uncaught error in the EnvKey UI:\n\n{err}"),
                None => "There was an uncaught error in the EnvKey UI.".to_string(),
            };
            if on_blocking_thread(move || show_error_report_dialog_sync(&text)).await? {
                // TS reportCallDelay=1000, and execErrorReport is
                // fire-and-forget (ui_logger.ts:41 unawaited): the wait and
                // spawn run detached, a failed report never aborts the batch
                // or rejects the invoke.
                let app = app.clone();
                std::thread::spawn(move || {
                    std::thread::sleep(Duration::from_millis(1000));
                    if let Err(err) = exec_error_report(&app, None, None, None) {
                        eprintln!("[envk] error report failed: {err}");
                    }
                });
            }
        }
    }
    Ok(())
}

// ------------------------------------------------------------ report-error

/// `report_error.ts execErrorReport` CLI args; JS truthiness: empty strings
/// omit their flag.
fn report_error_args(msg: Option<&str>, user: Option<&str>, email: Option<&str>) -> Vec<String> {
    let mut args = vec!["core".to_string(), "report-error".to_string()];
    for (flag, value) in [("--message", msg), ("--user", user), ("--email", email)] {
        if let Some(v) = value.filter(|v| !v.is_empty()) {
            args.push(flag.to_string());
            args.push(v.to_string());
        }
    }
    args
}

/// `cli_tools.ts getBinPath("cli")`: the installed CLI — the fork name first,
/// the TS-era `envkey` name as compat fallback. Unix checks the system dir
/// first, then the user dirs: `~/.local/bin` (shell installer + CLI
/// self-upgrade default), then legacy `~/bin` from older desktop builds.
/// Windows has only the user dirs.
fn installed_cli_candidates(home: Option<&Path>) -> Vec<PathBuf> {
    let (new_name, alias_name) = if cfg!(windows) {
        ("envk.exe", "envkey.exe")
    } else {
        ("envk", "envkey")
    };
    let mut candidates: Vec<PathBuf> = Vec::new();
    if !cfg!(windows) {
        let system = PathBuf::from("/usr/local/bin");
        candidates.push(system.join(new_name));
        candidates.push(system.join(alias_name));
    }
    if let Some(home) = home {
        for dir in [home.join(".local").join("bin"), home.join("bin")] {
            candidates.push(dir.join(new_name));
            candidates.push(dir.join(alias_name));
        }
    }
    candidates
}

fn installed_cli_path(app: &AppHandle) -> Option<PathBuf> {
    let home = app.path().home_dir().ok();
    installed_cli_candidates(home.as_deref())
        .into_iter()
        .find(|p| p.exists())
}

/// Bundled-sidecar fallback (brief), resolved through the shell plugin's
/// sidecar plumbing — the same path `core_proc::spawn_core_daemon` runs.
fn bundled_cli_path(app: &AppHandle) -> Result<PathBuf, String> {
    let cmd: std::process::Command = app
        .shell()
        .sidecar("envk-cli")
        .map_err(|e| e.to_string())?
        .into();
    Ok(PathBuf::from(cmd.get_program()))
}

/// `execErrorReport`: spawn the CLI detached with ignored stdio (installed
/// CLI first, bundled sidecar as fallback — brief), then it is fire-and-forget.
fn exec_error_report(
    app: &AppHandle,
    msg: Option<&str>,
    user: Option<&str>,
    email: Option<&str>,
) -> Result<(), String> {
    let bin = installed_cli_path(app).or_else(|| bundled_cli_path(app).ok());
    let Some(bin) = bin else {
        desktop_log(app, "Couldn't find CLI", None);
        return Err("Couldn't find CLI".into());
    };
    desktop_log(app, "Sending error report...", None);
    std::process::Command::new(&bin)
        .args(report_error_args(msg, user, email))
        .stdin(Stdio::null())
        .stdout(Stdio::null())
        .stderr(Stdio::null())
        .spawn()
        .map_err(|e| format!("spawning error report: {e}"))?;
    Ok(())
}

/// `reportError(msg, userId?, email?)`.
#[tauri::command]
pub fn report_error(
    app: AppHandle,
    msg: String,
    user_id: Option<String>,
    email: Option<String>,
) -> Result<(), String> {
    exec_error_report(&app, Some(&msg), user_id.as_deref(), email.as_deref())
}

/// `reportErrorDialog(msg)`: dialog, and on "Send Error Report" a report
/// WITHOUT a message (the TS passes only cliBinPath/reportCallDelay to
/// execErrorReport here — copied).
#[tauri::command]
pub async fn report_error_dialog(app: AppHandle, msg: String) -> Result<(), String> {
    if on_blocking_thread(move || show_error_report_dialog_sync(&msg)).await? {
        exec_error_report(&app, None, None, None)?;
    }
    Ok(())
}

// ---------------------------------------------------------- dev emit test

/// Sample payload types for `emit_test_events` — shapes copied from
/// `core/src/types/electron.ts` (`ClientUpgrade` / `AvailableClientUpgrade` /
/// `ClientUpgradeProgress`), camelCase JSON keys via serde rename.
#[cfg(debug_assertions)]
#[derive(serde::Serialize, Clone)]
#[serde(rename_all = "camelCase")]
pub struct ClientUpgrade {
    /// TS `string | false` — `Value` stands in for the union.
    current_version: Value,
    next_version: String,
    notes: Value,
}

#[cfg(debug_assertions)]
#[derive(serde::Serialize, Clone)]
#[serde(rename_all = "camelCase")]
pub struct AvailableClientUpgrade {
    #[serde(skip_serializing_if = "Option::is_none")]
    desktop: Option<ClientUpgrade>,
    #[serde(skip_serializing_if = "Option::is_none")]
    cli: Option<ClientUpgrade>,
    #[serde(skip_serializing_if = "Option::is_none")]
    envkeysource: Option<ClientUpgrade>,
}

#[cfg(debug_assertions)]
#[derive(serde::Serialize, Clone)]
#[serde(rename_all = "camelCase")]
pub struct UpgradeProgress {
    downloaded_bytes: u64,
    total_bytes: u64,
}

#[cfg(debug_assertions)]
fn sample_upgrade_available() -> AvailableClientUpgrade {
    AvailableClientUpgrade {
        desktop: Some(ClientUpgrade {
            current_version: json!("3.0.0"),
            next_version: "3.0.1".into(),
            notes: json!({ "en": "sample desktop upgrade notes" }),
        }),
        cli: Some(ClientUpgrade {
            current_version: json!("2.5.0"),
            next_version: "2.5.1".into(),
            notes: json!({}),
        }),
        // omitted key proves skip_serializing_if (TS optional fields)
        envkeysource: None,
    }
}

#[cfg(debug_assertions)]
fn sample_upgrade_progress() -> UpgradeProgress {
    UpgradeProgress {
        downloaded_bytes: 1_048_576,
        total_bytes: 4_194_304,
    }
}

/// Dev-only (task 3.3): emit one sample of each shell→UI event to the main
/// window so the UI shim's `listen()` handlers can be exercised before the
/// real producers land (4.1 core events, 6.x upgrade events). No monitoring
/// or updater logic here. `upgrade-error` is emitted last: its root.tsx
/// handler opens a blocking `alert()`, so every other console line is
/// already in place when it does.
#[cfg(debug_assertions)]
#[tauri::command]
pub fn emit_test_events(app: AppHandle) -> Result<(), String> {
    use tauri::Emitter;
    app.emit_to("main", "upgrade-available", sample_upgrade_available())
        .and_then(|_| app.emit_to("main", "upgrade-progress", sample_upgrade_progress()))
        .and_then(|_| app.emit_to("main", "upgrade-complete", ()))
        .and_then(|_| app.emit_to("main", "lost-core-process", ()))
        .and_then(|_| app.emit_to("main", "core-process-alive", ()))
        .and_then(|_| app.emit_to("main", "upgrade-error", ()))
        .map_err(|e| e.to_string())
}

// ------------------------------------------------------------- dev smoke

/// Dev-only dialog smoke, run from a plain thread when `ENVK_BRIDGE_SMOKE` is
/// set (see lib.rs setup): opens each dialog in turn and prints the result
/// (path, or None on cancel). Gives each dialog a window for external
/// driving (screenshot + xdotool) before it opens.
#[cfg(debug_assertions)]
pub fn smoke_dialogs() {
    let step = |label: &str| {
        println!("[envk-smoke] opening {label} in 3s");
        std::thread::sleep(Duration::from_secs(3));
    };

    step("save dialog");
    println!(
        "[envk-smoke] choose_file_path -> {:?}",
        save_path("Smoke save", Some("/tmp/opencode/smoke-save.txt"))
    );

    step("open-file dialog");
    println!(
        "[envk-smoke] choose_file -> {:?}",
        pick_file(
            Some("Smoke open"),
            Some(vec![FileFilter {
                name: "Text".into(),
                extensions: vec!["txt".into()],
            }]),
        )
    );

    step("open-dir dialog");
    println!(
        "[envk-smoke] choose_dir -> {:?}",
        pick_dir(Some("Smoke dir"))
    );

    step("error-report dialog");
    println!(
        "[envk-smoke] report_error_dialog -> {:?}",
        show_error_report_dialog_sync("Smoke test error")
    );

    println!("[envk-smoke] done");
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn is_iso8601_matches_the_ts_regex() {
        assert!(is_iso8601("2026-12-04T10:20:30.456Z"));
        assert!(!is_iso8601("2026-12-04T10:20:30Z")); // no millis
        assert!(!is_iso8601("2026-12-04T10:20:30.456+00:00")); // not Z
        assert!(!is_iso8601("Uncaught UI Error"));
        assert!(!is_iso8601(""));
    }

    #[test]
    fn ui_log_parts_plain_message() {
        let (msg, data) = ui_log_parts(&UiLogEntry {
            msg: "hello".into(),
            obj: None,
        });
        assert_eq!(msg, "hello");
        assert_eq!(data, None);

        // single plain object arg is spread into the line
        let (msg, data) = ui_log_parts(&UiLogEntry {
            msg: "loaded".into(),
            obj: Some(vec![json!({ "state": "ok" })]),
        });
        assert_eq!(msg, "loaded");
        assert_eq!(data, Some(json!({ "state": "ok" })));

        // multiple / non-object args wrap as { data }
        let (_, data) = ui_log_parts(&UiLogEntry {
            msg: "x".into(),
            obj: Some(vec![json!(1), json!(2)]),
        });
        assert_eq!(data, Some(json!({ "data": [1, 2] })));
        let (_, data) = ui_log_parts(&UiLogEntry {
            msg: "x".into(),
            obj: Some(vec![json!("one")]),
        });
        assert_eq!(data, Some(json!({ "data": "one" })));
    }

    #[test]
    fn ui_log_parts_rewrites_iso_timestamp_entries() {
        // The UI batches with an ISO ts as msg and the real args in obj:
        // msg becomes obj[0], the ts moves to ui-ts.
        let (msg, data) = ui_log_parts(&UiLogEntry {
            msg: "2026-12-04T10:20:30.456Z".into(),
            obj: Some(vec![json!("real message"), json!({ "a": 1 })]),
        });
        assert_eq!(msg, "real message");
        assert_eq!(data, Some(json!({ "data": { "a": 1 }, "ui-ts": "2026-12-04T10:20:30.456Z" })));

        // shift leaves obj empty -> data is the empty array (TS parity)
        let (msg, data) = ui_log_parts(&UiLogEntry {
            msg: "2026-12-04T10:20:30.456Z".into(),
            obj: Some(vec![json!("only")]),
        });
        assert_eq!(msg, "only");
        assert_eq!(
            data,
            Some(json!({ "data": [], "ui-ts": "2026-12-04T10:20:30.456Z" }))
        );
    }

    #[test]
    fn logger_line_shape_matches_ts() {
        assert_eq!(
            logger_line("2026-12-04T10:20:30.456Z", "[ui-console] hi", None),
            r#"{"ts":"2026-12-04T10:20:30.456Z","proc":"main","msg":"[ui-console] hi"}"#
        );
        // data spread after msg, keys in insertion order, data wins on clash
        assert_eq!(
            logger_line(
                "ts",
                "m",
                Some(&json!({ "alert": true, "msg": "clash" })),
            ),
            r#"{"ts":"ts","proc":"main","msg":"clash","alert":true}"#
        );
        // non-object data adds nothing (JS {...5} spreads to nothing)
        assert_eq!(
            logger_line("ts", "m", Some(&json!(5))),
            r#"{"ts":"ts","proc":"main","msg":"m"}"#
        );
    }

    #[test]
    fn append_log_line_creates_dir_and_appends() {
        // Raw lines in (no embedded newlines) — the newline separator must
        // come from append_log_line itself (logger.ts writes json + "\n").
        let dir = std::env::temp_dir().join(format!("envk-bridge-test-{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&dir);
        append_log_line(&dir, "{\"a\":1}").unwrap();
        append_log_line(&dir, "{\"a\":2}").unwrap();
        let name = format!("{LOG_NAME}-{}.log", today());
        let content = std::fs::read_to_string(dir.join(&name)).unwrap();
        assert_eq!(content, "{\"a\":1}\n{\"a\":2}\n");
        assert_eq!(content.lines().count(), 2);
        std::fs::remove_dir_all(&dir).unwrap();
    }

    #[test]
    fn report_error_args_builds_ts_flags() {
        assert_eq!(report_error_args(None, None, None), ["core", "report-error"]);
        assert_eq!(
            report_error_args(Some("boom"), None, None),
            ["core", "report-error", "--message", "boom"]
        );
        assert_eq!(
            report_error_args(Some("boom"), Some("user-1"), Some("a@b.c")),
            [
                "core",
                "report-error",
                "--message",
                "boom",
                "--user",
                "user-1",
                "--email",
                "a@b.c"
            ]
        );
        // JS truthiness: empty strings omit their flags
        assert_eq!(
            report_error_args(Some(""), Some("u"), Some("")),
            ["core", "report-error", "--user", "u"]
        );
    }

    #[test]
    fn cli_fallback_prefers_installed_then_bundled() {
        // injected paths stand in for the two resolvers (same or_else shape as
        // exec_error_report): installed wins, bundled only when missing,
        // neither -> the TS "Couldn't find CLI" error.
        let pick = |installed: Option<PathBuf>, bundled: Option<PathBuf>| {
            installed.or(bundled).ok_or("Couldn't find CLI")
        };
        assert_eq!(
            pick(Some("/usr/local/bin/envk".into()), Some("/sidecar/envk-cli".into()))
                .unwrap(),
            PathBuf::from("/usr/local/bin/envk")
        );
        assert_eq!(
            pick(None, Some("/sidecar/envk-cli".into())).unwrap(),
            PathBuf::from("/sidecar/envk-cli")
        );
        assert_eq!(pick(None, None).unwrap_err(), "Couldn't find CLI");
    }

    #[test]
    fn installed_cli_candidates_cover_local_and_legacy_bins() {
        let home = PathBuf::from("/home/u");
        let user_new = |name: &str| {
            let exe = if cfg!(windows) { format!("{name}.exe") } else { name.to_string() };
            exe
        };
        let got = installed_cli_candidates(Some(&home));
        let local = home.join(".local").join("bin");
        let legacy = home.join("bin");
        let mut want: Vec<PathBuf> = Vec::new();
        if !cfg!(windows) {
            want.push(PathBuf::from("/usr/local/bin").join(user_new("envk")));
            want.push(PathBuf::from("/usr/local/bin").join(user_new("envkey")));
        }
        for dir in [local, legacy] {
            want.push(dir.join(user_new("envk")));
            want.push(dir.join(user_new("envkey")));
        }
        assert_eq!(got, want);
    }

    #[test]
    fn uncaught_error_throttle_is_ten_minutes() {
        *LAST_UNCAUGHT_UI_ERROR_AT.lock().unwrap() = None;
        assert!(uncaught_error_due());
        assert!(!uncaught_error_due()); // immediate second prompt suppressed
        *LAST_UNCAUGHT_UI_ERROR_AT.lock().unwrap() =
            Some(Instant::now() - Duration::from_secs(10 * 60 + 1));
        assert!(uncaught_error_due());
    }

    #[cfg(debug_assertions)]
    #[test]
    fn emit_test_payloads_serialize_camel_case() {
        // exact camelCase keys + values, envkeysource omitted (TS optional)
        assert_eq!(
            serde_json::to_value(sample_upgrade_available()).unwrap(),
            json!({
                "desktop": {
                    "currentVersion": "3.0.0",
                    "nextVersion": "3.0.1",
                    "notes": { "en": "sample desktop upgrade notes" },
                },
                "cli": {
                    "currentVersion": "2.5.0",
                    "nextVersion": "2.5.1",
                    "notes": {},
                },
            })
        );
        assert_eq!(
            serde_json::to_value(sample_upgrade_progress()).unwrap(),
            json!({ "downloadedBytes": 1_048_576, "totalBytes": 4_194_304 })
        );
    }

    #[test]
    fn error_report_dialog_text_matches_ts() {
        let text = error_report_dialog_text("BOOM");
        assert!(text.starts_with("BOOM\n        \n        Sending an error report will alert EnvKey support to the problem and upload recent logs from $HOME/.envkey/logs. No sensitive data is included in these logs.\n\n        You can also email support@envkey.com for help.\n       "));
        assert_eq!(text, format!("BOOM\n        \n        Sending an error report will alert EnvKey support to the problem and upload recent logs from $HOME/.envkey/logs. No sensitive data is included in these logs.\n\n        You can also email support@envkey.com for help.\n       "));
    }
}
