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
//! Task 4.1 (crash monitoring) and 4.2 (version-upgrade stop/restart) extend
//! this module; `is_alive` and `spawn_core_daemon` are kept separable for them.

use std::io::{Read, Write};
use std::net::{Ipv4Addr, SocketAddr, TcpStream};
use std::time::{Duration, Instant};

use tauri::AppHandle;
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
/// daemonizes the core process itself; we do not own the daemon pid (4.1).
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

    while let Some(event) = rx.blocking_recv() {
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
    Err("Error starting core process daemon from CLI: no exit event".into())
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
