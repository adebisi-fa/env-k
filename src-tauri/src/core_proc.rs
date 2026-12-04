//! Spawn + health-check for the bundled CLI core process.
//!
//! Behavior copied from the TS, not invented:
//! - Spawn args/env from `public/app/client/electron/src/core_proc.ts`:
//!   `spawn(BUNDLED_CLI_PATH, ["core", "start"], { env: { LOG_REQUESTS: "1" },
//!   stdio: "ignore" })`, waiting for exit code 0 (the CLI daemonizes the core
//!   process and exits). Node's `env` option replaces the environment, so we
//!   `env_clear()` + set `LOG_REQUESTS=1` to match byte-for-byte.
//! - Health semantics from `public/app/core/src/lib/core_proc/index.ts`
//!   `isAlive`: GET `/alive` on the status port 19049 first, falling back to
//!   the main port 19047; alive iff a 200 JSON body carries `cliVersion`.
//! - Poll loop mirrors `startCore`: sleep 200 ms, `isAlive(200)`, give up
//!   after 60 s (the TS skips the timeout under NODE_ENV=development; we
//!   always enforce it per the task brief).
//!
//! Task 4.1 adds the crash monitor (`run_monitor` / `spawn_monitor`); task
//! 4.2 (version-upgrade stop/restart) extends this module; `is_alive` and
//! `spawn_core_daemon` are kept separable for it.

use std::io::{Read, Write};
use std::net::{Ipv4Addr, SocketAddr, TcpStream};
use std::sync::atomic::{AtomicBool, AtomicUsize, Ordering};
use std::time::{Duration, Instant};

use tauri::{AppHandle, Emitter};
use tauri_plugin_shell::process::CommandEvent;
use tauri_plugin_shell::ShellExt;

/// Same ports as `CORE_PROC_MAIN_PORT` / `CORE_PROC_STATUS_PORT` in the TS.
pub const CORE_PROC_MAIN_PORT: u16 = 19047;
pub const CORE_PROC_STATUS_PORT: u16 = 19049;

/// TS CORE_START_TIMEOUT.
const CORE_START_TIMEOUT: Duration = Duration::from_secs(60);
/// TS startCore poll: `wait(200)` then `isAlive(200)`.
const POLL_INTERVAL: Duration = Duration::from_millis(200);
/// TS `isAlive()` default timeout, used for the already-running check.
const ADOPT_CHECK_TIMEOUT: Duration = Duration::from_secs(10);
/// TS CHECK_ALIVE_INTERVAL (`checkAliveLoop` poll period).
const CHECK_ALIVE_INTERVAL: Duration = Duration::from_millis(2000);

/// Ensure a core process answers the health check: adopt one that is already
/// running (TS `isAlive` early-return; the version-comparison restart is task
/// 4.2), otherwise spawn the bundled daemon and poll until it is alive.
/// Returns the core process's reported `cliVersion`.
pub fn start_core(app: &AppHandle) -> Result<String, String> {
    if let Some(version) = is_alive(ADOPT_CHECK_TIMEOUT) {
        println!("[envk] core process already running (v{version}) — adopting");
        return Ok(version);
    }

    println!("[envk] starting core process daemon via CLI");
    spawn_core_daemon(app)?;

    println!("[envk] waiting for core process alive...");
    let start = Instant::now();
    loop {
        std::thread::sleep(POLL_INTERVAL);
        if let Some(version) = is_alive(POLL_INTERVAL) {
            println!("[envk] core process alive (v{version})");
            return Ok(version);
        }
        if start.elapsed() > CORE_START_TIMEOUT {
            return Err(format!(
                "Starting core process timed out ({}s)",
                CORE_START_TIMEOUT.as_secs()
            ));
        }
    }
}

/// TS `checkAliveLoop` (core_proc.ts:130-150): poll every `interval` while the
/// core process answers; on death emit `lost-core-process`, restart (`start_core`
/// — TS `startCore(true)`), and on success emit `core-process-alive` (the TS
/// emits it inside `startCore`, line 122 — the restart path's only emit).
///
/// TS parity notes:
/// - The TS reschedules via `setTimeout` only while alive; a rejected
///   `await startCore(true)` leaves the loop unscheduled — monitoring silently
///   stops after a failed restart. Mirrored: `restart` returning Err logs and
///   returns.
/// - The TS headless branch (`getWin()` falsy → `app.quit()`) has no Tauri
///   equivalent: the window is the app; no window means the app is exiting.
/// - The TS also emits `core-process-alive` on the *initial* `startCore`
///   (lines 56/122). That emit belongs to the startup path, not this loop, and
///   is a UI no-op there (`isStartingCore` starts false), so it is not ported.
///
/// Injectable seam (brief): `check` / `restart` / `emit` are parameters so
/// `cargo test` drives alive→lost→alive without a real process or window;
/// `interval` and the `stop` flag bound the loop in tests. Production uses
/// `spawn_monitor`.
pub fn run_monitor(
    interval: Duration,
    stop: &AtomicBool,
    mut check: impl FnMut() -> bool,
    mut restart: impl FnMut() -> Result<(), String>,
    mut emit: impl FnMut(&str),
) {
    loop {
        if stop.load(Ordering::Relaxed) {
            return;
        }
        if check() {
            // TS: setTimeout(checkAliveLoop, CHECK_ALIVE_INTERVAL)
            std::thread::sleep(interval);
            continue;
        }
        println!(
            "[envk] core process died while UI is running. \
             Notifying UI window and restarting core process..."
        );
        emit("lost-core-process");
        match restart() {
            // TS resumes the loop immediately after a successful restart
            // (startCore calls checkAliveLoop() itself) — no extra sleep here.
            Ok(()) => emit("core-process-alive"),
            Err(err) => {
                eprintln!("[envk] core process restart failed: {err} — health monitor stopped");
                return;
            }
        }
    }
}

/// Start the monitor thread once `start_core` has succeeded (the TS
/// `startCore` ends by calling `checkAliveLoop`). Spawned exactly once at
/// startup — the restart path calls `start_core` directly, never this.
pub fn spawn_monitor(app: AppHandle) {
    std::thread::spawn(move || {
        let stop = AtomicBool::new(false); // never set: runs for the process lifetime
        run_monitor(
            CHECK_ALIVE_INTERVAL,
            &stop,
            || is_alive(ADOPT_CHECK_TIMEOUT).is_some(),
            || start_core(&app).map(|_| ()),
            |event| {
                if let Err(err) = app.emit_to("main", event, ()) {
                    eprintln!("[envk] emitting {event} failed: {err}");
                }
            },
        );
    });
}

/// TS `isAlive`: GET `/alive` on the status port, falling back to the main
/// port. Returns the reported `cliVersion` when a core process answers.
pub fn is_alive(timeout: Duration) -> Option<String> {
    [CORE_PROC_STATUS_PORT, CORE_PROC_MAIN_PORT]
        .into_iter()
        .find_map(|port| {
            let body = http_get_ok(port, "/alive", timeout)?;
            serde_json::from_str::<serde_json::Value>(&body)
                .ok()?
                .get("cliVersion")?
                .as_str()
                .map(str::to_string)
        })
}

/// Spawn the sidecar `envkey-cli core start` and wait for it to exit 0,
/// mirroring the TS spawn (args, env replacement, ignored stdio). The CLI
/// daemonizes the core process itself; we do not own the daemon pid — the
/// monitor (4.1) watches `/alive`, not a pid.
pub fn spawn_core_daemon(app: &AppHandle) -> Result<(), String> {
    let (mut rx, _child) = app
        .shell()
        .sidecar("envkey-cli")
        .map_err(|e| format!("resolving sidecar: {e}"))?
        .args(["core", "start"])
        .env_clear()
        .envs([("LOG_REQUESTS", "1")])
        .spawn()
        .map_err(|e| format!("spawning core start: {e}"))?;

    // Bounded wait (2.3 carry-forward): the TS waits unbounded on
    // `child.on("exit")`; a wedged `core start` would then hang this restart
    // path (and the monitor) forever. Poll `try_recv` against the same 60 s
    // budget as the alive poll — deliberate deviation from TS parity.
    // (tokio 1.54 has no recv_timeout; blocking_recv can't be bounded.)
    let deadline = Instant::now() + CORE_START_TIMEOUT;
    loop {
        let event = match rx.try_recv() {
            Ok(event) => event,
            // tokio's TryRecvError variants (tokio added as direct dep only
            // to name this type)
            Err(tokio::sync::mpsc::error::TryRecvError::Disconnected) => {
                return Err("Error starting core process daemon from CLI: no exit event".into());
            }
            Err(_) => {
                if Instant::now() > deadline {
                    return Err(format!(
                        "Error starting core process daemon from CLI: no exit event within {}s",
                        CORE_START_TIMEOUT.as_secs()
                    ));
                }
                std::thread::sleep(Duration::from_millis(50));
                continue;
            }
        };
        match event {
            CommandEvent::Terminated(payload) => {
                return match payload.code {
                    Some(0) => Ok(()),
                    Some(code) => Err(format!(
                        "Error starting core process daemon from CLI: Process exited with code {code}"
                    )),
                    None => Err(format!(
                        "Error starting core process daemon from CLI: Process killed by signal {:?}",
                        payload.signal
                    )),
                };
            }
            CommandEvent::Error(msg) => {
                return Err(format!(
                    "Error starting core process daemon from CLI: {msg}"
                ));
            }
            // Stdout/Stderr: ignored, matching the TS `stdio: "ignore"`.
            _ => {}
        }
    }
}

/// Minimal plain-HTTP GET over loopback (no new dependency; the core process
/// is a local HTTP server). Returns the body iff the status line is 200.
fn http_get_ok(port: u16, path: &str, timeout: Duration) -> Option<String> {
    let addr = SocketAddr::from((Ipv4Addr::LOCALHOST, port));
    let mut sock = TcpStream::connect_timeout(&addr, timeout).ok()?;
    sock.set_read_timeout(Some(timeout)).ok()?;
    sock.set_write_timeout(Some(timeout)).ok()?;
    sock.write_all(
        format!("GET {path} HTTP/1.1\r\nHost: {addr}\r\nConnection: close\r\n\r\n").as_bytes(),
    )
    .ok()?;
    let mut buf = String::new();
    // The core process honors Connection: close; the read timeout bounds a
    // server that does not.
    sock.read_to_string(&mut buf).ok()?;
    let (head, body) = buf.split_once("\r\n\r\n")?;
    head.lines().next()?.contains(" 200 ").then(|| body.to_string())
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::sync::Mutex;

    /// Drive `run_monitor` with a scripted check sequence: one scripted bool
    /// per poll; the loop is stopped (and the test ends) once the script runs
    /// out. A check past the end panics — proving the loop polled exactly the
    /// expected number of times.
    fn run_scripted(script: Vec<bool>, restart_result: Result<(), String>) -> (Vec<String>, usize) {
        let script = Mutex::new(script);
        let events: Mutex<Vec<String>> = Mutex::new(vec![]);
        let restart_count = AtomicUsize::new(0);
        let stop = AtomicBool::new(false);
        run_monitor(
            Duration::from_millis(1),
            &stop,
            || {
                let mut s = script.lock().unwrap();
                let alive = s.remove(0);
                if s.is_empty() {
                    stop.store(true, Ordering::Relaxed);
                }
                alive
            },
            || {
                restart_count.fetch_add(1, Ordering::Relaxed);
                restart_result.clone()
            },
            |e| events.lock().unwrap().push(e.to_string()),
        );
        (events.into_inner().unwrap(), restart_count.load(Ordering::Relaxed))
    }

    #[test]
    fn check_alive_interval_matches_ts() {
        assert_eq!(CHECK_ALIVE_INTERVAL, Duration::from_millis(2000));
    }

    #[test]
    fn monitor_alive_lost_alive_event_order() {
        // alive, alive (silent), dead -> restart -> alive, alive (stop)
        let (events, restarts) = run_scripted(vec![true, true, false, true, true], Ok(()));
        assert_eq!(events, ["lost-core-process", "core-process-alive"]);
        assert_eq!(restarts, 1);
    }

    #[test]
    fn monitor_emits_nothing_while_alive() {
        let (events, restarts) = run_scripted(vec![true; 5], Ok(()));
        assert!(events.is_empty(), "spurious events: {events:?}");
        assert_eq!(restarts, 0);
    }

    #[test]
    fn monitor_resumes_after_restart_second_crash_reemits() {
        // a second death after a successful restart re-runs the lost/restart/
        // alive sequence — the loop keeps running (TS: startCore reschedules)
        let (events, restarts) = run_scripted(vec![true, false, true, false, true], Ok(()));
        assert_eq!(
            events,
            ["lost-core-process", "core-process-alive", "lost-core-process", "core-process-alive"]
        );
        assert_eq!(restarts, 2);
    }

    #[test]
    fn monitor_stops_after_failed_restart_without_alive_event() {
        // exactly one check: a second poll would panic on the empty script
        // (TS parity — a rejected startCore(true) never reschedules the loop)
        let (events, restarts) = run_scripted(vec![false], Err("boom".into()));
        assert_eq!(events, ["lost-core-process"]); // no core-process-alive lie
        assert_eq!(restarts, 1);
    }

    #[test]
    fn http_get_ok_parses_alive_response() {
        let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let port = listener.local_addr().unwrap().port();
        std::thread::spawn(move || {
            let (mut sock, _) = listener.accept().unwrap();
            // Read until end of headers (client waits for the response, so no EOF yet).
            let mut req = Vec::new();
            let mut byte = [0u8; 1];
            while !req.ends_with(b"\r\n\r\n") && sock.read(&mut byte).unwrap() == 1 {
                req.push(byte[0]);
            }
            assert!(String::from_utf8_lossy(&req).starts_with("GET /alive HTTP/1.1"));
            let _ = write!(
                sock,
                "HTTP/1.1 200 OK\r\nContent-Length: 22\r\nConnection: close\r\n\r\n{{\"cliVersion\":\"9.9.9\"}}"
            );
        });
        let body = http_get_ok(port, "/alive", Duration::from_secs(2)).expect("200 body");
        let version = serde_json::from_str::<serde_json::Value>(&body)
            .ok()
            .and_then(|j| j.get("cliVersion").and_then(|v| v.as_str()).map(str::to_string));
        assert_eq!(version.as_deref(), Some("9.9.9"));

        // Listener gone => connection refused => None (no panic).
        assert!(http_get_ok(port, "/alive", Duration::from_millis(100)).is_none());
    }
}
