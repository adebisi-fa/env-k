//! Spawn + health-check for the bundled CLI core process.
//!
//! Behavior copied from the TS, not invented:
//! - Spawn args/env from `public/app/client/electron/src/core_proc.ts`:
//!   `spawn(BUNDLED_CLI_PATH, ["core", "start"], { env: { LOG_REQUESTS: "1" },
//!   stdio: "ignore" })`, waiting for exit code 0 (the CLI daemonizes the core
//!   process and exits). Node's `env` option replaces the environment, so we
//!   `env_clear()` + set `LOG_REQUESTS=1` to match byte-for-byte.
//!   Fork difference: `--auth-mode ua` is explicit because the CLI defaults to
//!   token (the Web UI seam); the desktop UI authenticates with the window's
//!   EnvKey-Client User-Agent.
//! - Health semantics from `public/app/core/src/lib/core_proc/index.ts`
//!   `isAlive`: GET `/alive` on the status port 19049 first, falling back to
//!   the main port 19047; alive iff a 200 JSON body carries `cliVersion`.
//! - Poll loop mirrors `startCore`: sleep 200 ms, `isAlive(200)`, give up
//!   after 60 s (the TS skips the timeout under NODE_ENV=development; we
//!   always enforce it per the task brief).
//!
//! Task 4.1 adds the crash monitor (`run_monitor` / `spawn_monitor`); task
//! 4.2 adds the stale-version upgrade (`version_is_older` /
//! `escalate_stale_stop`), copied from the TS `startCore` stale branch
//! (`core_proc.ts:20-52`) and `stop` (`core/src/lib/core_proc/index.ts:67-90`).

use std::ffi::OsString;
use std::io::{Read, Write};
use std::net::{Ipv4Addr, SocketAddr, TcpStream};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::OnceLock;
use std::time::{Duration, Instant};

use tauri::{AppHandle, Emitter};
use tauri_plugin_shell::process::{CommandChild, CommandEvent};
use tauri_plugin_shell::ShellExt;

use crate::version::{version_is_older, version_tuple};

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
/// TS `stop` maxWait for the core to die after GET /stop (index.ts:79).
const STOP_MAX_WAIT: Duration = Duration::from_secs(7);
/// TS `stop` fetch timeout (index.ts:69).
const STOP_REQUEST_TIMEOUT: Duration = Duration::from_millis(2000);
/// Bounded wait for the one-shot `envk-cli --version` (not in the TS — the
/// TS reads its bundled version from package.json at build time).
const VERSION_TIMEOUT: Duration = Duration::from_secs(10);

/// Ensure a core process answers the health check: adopt one that is already
/// running at the bundled version (TS `isAlive` early-return), replace one
/// running an older version (TS stale branch, `core_proc.ts:20-52` — task
/// 4.2), otherwise spawn the bundled daemon and poll until it is alive.
/// Returns the core process's reported `cliVersion`.
pub fn start_core(app: &AppHandle) -> Result<String, String> {
    if let Some(version) = is_alive(ADOPT_CHECK_TIMEOUT) {
        match bundled_version(app) {
            Ok(bundled) if version_is_older(&version, &bundled) => {
                println!(
                    "[envk] core process is running an outdated version \
                     (v{version} < bundled v{bundled}). Stopping and retrying..."
                );
                // We never own the daemon pid: `core start` daemonizes and the
                // CLI exits (see spawn_core_daemon), so rung 2 is None and the
                // lsof listener kill covers it.
                if !escalate_stale_stop(
                    None,
                    stop_core_http,
                    || is_alive(ADOPT_CHECK_TIMEOUT).is_some(),
                    kill_pid,
                    kill_listeners_on_main_port,
                    std::thread::sleep,
                ) {
                    return Err(
                        "Couldn't stop EnvKey core process that is running an outdated version."
                            .into(),
                    );
                }
                // fall through: spawn the bundled daemon below
            }
            Ok(_) => {
                println!("[envk] core process already running (v{version}) — adopting");
                return Ok(version);
            }
            Err(err) => {
                // Can't determine the bundled version — adopt rather than
                // kill a possibly-current core (TS semver.valid guard spirit).
                eprintln!(
                    "[envk] could not determine bundled CLI version ({err}) \
                     — adopting running core v{version}"
                );
                return Ok(version);
            }
        }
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

/// Bundled sidecar version, from `envk-cli --version` (prints e.g. `2.5.0`),
/// run ONCE at startup and cached (brief). The TS equivalent is the build-time
/// `import { version } from "../../cli/package.json"`.
fn bundled_version(app: &AppHandle) -> Result<String, String> {
    static CACHED: OnceLock<String> = OnceLock::new();
    if let Some(version) = CACHED.get() {
        return Ok(version.clone());
    }

    let (mut rx, _child) = app
        .shell()
        .sidecar("envk-cli")
        .map_err(|e| format!("resolving sidecar: {e}"))?
        .args(["--version"])
        .env_clear()
        .spawn()
        .map_err(|e| format!("spawning --version: {e}"))?;

    let mut out = String::new();
    let deadline = Instant::now() + VERSION_TIMEOUT;
    loop {
        match rx.try_recv() {
            Ok(CommandEvent::Stdout(bytes)) => out.push_str(&String::from_utf8_lossy(&bytes)),
            Ok(CommandEvent::Terminated(payload)) if payload.code == Some(0) => break,
            Ok(CommandEvent::Terminated(payload)) => {
                return Err(format!("`--version` exited with code {:?}", payload.code));
            }
            Ok(CommandEvent::Error(msg)) => return Err(format!("`--version` failed: {msg}")),
            Ok(_) => {}
            Err(tokio::sync::mpsc::error::TryRecvError::Disconnected) => break,
            Err(_) => {
                if Instant::now() > deadline {
                    return Err(format!("`--version` timed out ({}s)", VERSION_TIMEOUT.as_secs()));
                }
                std::thread::sleep(Duration::from_millis(20));
            }
        }
    }
    let version = out.trim().lines().next().unwrap_or("").trim().to_string();
    if version_tuple(&version).is_none() {
        return Err(format!("unparseable `--version` output {version:?}"));
    }
    let _ = CACHED.set(version.clone());
    Ok(version)
}

/// TS `stop` (core/src/lib/core_proc/index.ts:67-90): GET `/stop` on the main
/// port (2 s timeout); if it answered, poll `isAlive(200)` every 20 ms until
/// the core is gone, giving up after 7 s. True iff the core stopped.
fn stop_core_http() -> bool {
    if http_get_ok(CORE_PROC_MAIN_PORT, "/stop", STOP_REQUEST_TIMEOUT).is_none() {
        return false;
    }
    let start = Instant::now();
    while is_alive(Duration::from_millis(200)).is_some() {
        if start.elapsed() > STOP_MAX_WAIT {
            return false;
        }
        std::thread::sleep(Duration::from_millis(20));
    }
    true
}

/// TS stale-version escalation ladder (`core_proc.ts:25-52`), plus the brief's
/// owned-pid kill between the graceful stop and the port kill:
/// 1. graceful HTTP stop;
/// 2. kill the owned pid, if we spawned it (never in production — the CLI
///    daemonizes; kept as the task-text rung and a tested seam);
/// 3. last-resort kill of the listeners on the main port (`lsof`);
/// then stop again and retry `stop` up to 4 times with TS backoff
/// `500 * (i + 2)` ms. Returns true iff the core is down (TS
/// `stopRes || !(await isAlive())`, line 46) — caller then starts bundled.
///
/// Injectable seams (brief): `stop_http` / `alive` / `kill_pid` /
/// `kill_port` / `sleep` so `cargo test` drives every branch without a real
/// process.
fn escalate_stale_stop(
    owned_pid: Option<u32>,
    mut stop_http: impl FnMut() -> bool,
    mut alive: impl FnMut() -> bool,
    mut kill_pid: impl FnMut(u32),
    mut kill_port: impl FnMut(),
    mut sleep: impl FnMut(Duration),
) -> bool {
    let mut stop_res = stop_http();
    if !stop_res || alive() {
        if let Some(pid) = owned_pid {
            kill_pid(pid);
        }
        kill_port();
        // Deviation from TS core_proc.ts:34 (unconditional second stop): we only
        // re-stop when the core is still alive — same outcome, skips ~7s of
        // retry sleeps when the first stop already worked.
        stop_res = stop_http();
    }
    let mut i = 0;
    while !stop_res || alive() {
        sleep(Duration::from_millis(500 * (i + 2)));
        stop_res = stop_http();
        i += 1;
        if i > 3 {
            break;
        }
    }
    stop_res || !alive()
}

/// SIGKILL a pid (`fkill force: true` semantics).
fn kill_pid(pid: u32) {
    if let Err(err) = std::process::Command::new("kill").args(["-9", &pid.to_string()]).status() {
        eprintln!("[envk] kill -9 {pid} failed: {err}");
    }
}

/// Last-resort kill of whatever listens on the main port. `lsof` per the task
/// text, narrowed with `-sTCP:LISTEN`: plain `-ti :PORT` also matches
/// client-side (and TIME_WAIT) sockets — including this app's own health-check
/// sockets — and would SIGKILL the app itself. TS `fkill(':port')` resolves
/// listeners only (kill-port uses `-sTCP:LISTEN` under the hood), so this
/// matches TS semantics. Note the split `-t -iTCP:PORT` flags: combined
/// `-ti -iTCP:PORT` makes `-i` swallow the next arg as its spec and match
/// every listener on the host (verified on host).
fn kill_listeners_on_main_port() {
    let Ok(out) = std::process::Command::new("lsof")
        .args(["-t", &format!("-iTCP:{CORE_PROC_MAIN_PORT}"), "-sTCP:LISTEN"])
        .output()
    else {
        eprintln!("[envk] lsof not available for last-resort port kill");
        return;
    };
    for line in String::from_utf8_lossy(&out.stdout).lines() {
        if let Ok(pid) = line.trim().parse::<u32>() {
            kill_pid(pid);
        }
    }
}

/// Environment for the sidecar spawn. The TS replacement semantics
/// (`env_clear`) are kept, but the Go port needs the platform home variables:
///
/// - **HOME / USERPROFILE / APPDATA / XDG_CONFIG_HOME / XDG_DATA_HOME
///   (binding, task 4.3)**: normal Windows launches carry USERPROFILE (and
///   APPDATA), not HOME; carrying both means a Windows sidecar resolves the
///   same config dir (`%APPDATA%\envkey\Config`) as the launching shell.
///   `require_sidecar_home` accepts HOME first, then USERPROFILE, and fails
///   closed only when neither exists. With HOME absent, Node's
///   `os.homedir()` (the TS core) falls back to the account's
///   passwd home; the CGO-free Go binary does the same (`os/user` on darwin
///   calls libc `getpwuid_r` via `cgo_import_dynamic`, so it is
///   OpenDirectory-capable; on Linux it reads `/etc/passwd` and misses NSS
///   users such as LDAP/sssd). Either way the fallback resolves the *real*
///   account home — exactly the task 4.2 incident (a respawned sidecar with a
///   cleared environment reached the real `~/.config/envkey`). The values are
///   read from THIS process (the launching shell) and never looked up in
///   passwd: in dev that is the sandbox HOME, and a crash-monitor respawn
///   inherits the same environment. Linux NSS is the genuine CGO/passwd
///   divergence: a user resolvable only through NSS has no `/etc/passwd` entry.
/// - **SSL_CERT_FILE / SSL_CERT_DIR (debug builds only)**: the parity/dev
///   stack serves HTTPS through a local mkcert proxy; the app is launched with
///   the CA path and Go reads system roots from it. Release builds keep the
///   TS's empty environment; production hosts use the system trust store.
///
/// `vars` is injected as a lookup function so `cargo test` exercises the
/// allowlist without mutating the process environment.
fn sidecar_env_from(vars: impl Fn(&str) -> Option<OsString>) -> Vec<(String, String)> {
    let mut env = vec![("LOG_REQUESTS".to_string(), "1".to_string())];

    let mut keys: Vec<&str> = vec![
        "HOME",
        "USERPROFILE",
        "APPDATA",
        "XDG_CONFIG_HOME",
        "XDG_DATA_HOME",
    ];
    #[cfg(debug_assertions)]
    keys.extend(["SSL_CERT_FILE", "SSL_CERT_DIR"]);

    for key in keys {
        if let Some(value) = vars(key) {
            if !value.is_empty() {
                env.push((key.to_string(), value.to_string_lossy().into_owned()));
            }
        }
    }
    env
}

fn sidecar_env() -> Vec<(String, String)> {
    sidecar_env_from(|key| std::env::var_os(key))
}

/// Fail closed when the sidecar would have no home. HOME wins where it exists
/// (unix and dev sandboxes); USERPROFILE is the Windows launch value. The Go
/// core's `state.HomeDir` falls back to the account's passwd home, so a
/// desktop launch with neither set would reach the real `~/.config/envkey` —
/// the task 4.2 incident class. `spawn_sidecar` must never start the sidecar
/// without one; the CLI keeps the fallback for non-desktop use.
fn require_sidecar_home(env: &[(String, String)]) -> Result<String, String> {
    for key in ["HOME", "USERPROFILE"] {
        if let Some((_, home)) = env.iter().find(|(name, _)| name == key) {
            if !home.is_empty() {
                return Ok(home.clone());
            }
        }
    }
    Err("Error starting core process: neither HOME nor USERPROFILE is set, \
         refusing to fall back to the OS account home."
        .into())
}

/// Spawn result for the one-shot `core start` CLI child.
type SidecarSpawn = (tokio::sync::mpsc::Receiver<CommandEvent>, CommandChild);

/// One-line spawn record for the app log: the sidecar path we expect Tauri to
/// resolve (`<exe dir>/envk-cli[.exe]`) and the carried HOME, so evidence can
/// prove the child did not fall back to a passwd home. Paths only — no tokens
/// or key material.
fn spawn_sidecar(app: &AppHandle) -> Result<SidecarSpawn, String> {
    let name = format!("envk-cli{}", std::env::consts::EXE_SUFFIX);
    let program = std::env::current_exe()
        .ok()
        .and_then(|exe| exe.parent().map(|dir| dir.join(&name)))
        .map(|path| path.display().to_string())
        .unwrap_or(name);
    let env = sidecar_env();
    let home = require_sidecar_home(&env)?;
    println!("[envk] spawning sidecar {program} core start --auth-mode ua (home={home})");
    app.shell()
        .sidecar("envk-cli")
        .map_err(|e| format!("resolving sidecar: {e}"))?
        .args(["core", "start", "--auth-mode", "ua"])
        .env_clear()
        .envs(env)
        .spawn()
        .map_err(|e| format!("spawning core start: {e}"))
}

/// Spawn the sidecar `envk-cli core start` and wait for it to exit 0,
/// mirroring the TS spawn (args, env replacement, ignored stdio). The CLI
/// daemonizes the core process itself; we do not own the daemon pid — the
/// monitor (4.1) watches `/alive`, not a pid.
pub fn spawn_core_daemon(app: &AppHandle) -> Result<(), String> {
    let (mut rx, _child) = spawn_sidecar(app)?;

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
    use std::sync::atomic::AtomicUsize;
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

    /// Drive `escalate_stale_stop` with scripted stop/alive results (a call
    /// past the end panics — proving exact call counts) and record the kills
    /// and sleeps. Returns (outcome, stop_calls, killed_pids, port_kills, sleeps).
    fn run_escalation(
        stops: Vec<bool>,
        alives: Vec<bool>,
        owned: Option<u32>,
    ) -> (bool, usize, Vec<u32>, usize, Vec<Duration>) {
        let mut stops = stops.into_iter();
        let mut alives = alives.into_iter();
        let mut killed = vec![];
        let mut port_kills = 0;
        let mut sleeps = vec![];
        let mut stop_calls = 0;
        let ok = escalate_stale_stop(
            owned,
            || {
                stop_calls += 1;
                stops.next().expect("stop_http called past script")
            },
            || alives.next().expect("alive called past script"),
            |pid| killed.push(pid),
            || port_kills += 1,
            |d| sleeps.push(d),
        );
        (ok, stop_calls, killed, port_kills, sleeps)
    }

    #[test]
    fn escalation_graceful_stop_first_try_never_kills() {
        // stop ok; alive checked twice (post-stop guard + loop condition), both false
        let (ok, stops, killed, port_kills, sleeps) =
            run_escalation(vec![true], vec![false, false], None);
        assert!(ok);
        assert_eq!((stops, killed.len(), port_kills), (1, 0, 0));
        assert!(sleeps.is_empty());
    }

    #[test]
    fn escalation_kills_port_after_failed_graceful_stop() {
        // stop false -> short-circuit (no alive) -> port kill -> stop ok
        let (ok, stops, killed, port_kills, sleeps) = run_escalation(vec![false, true], vec![false], None);
        assert!(ok);
        assert_eq!((stops, killed.len(), port_kills), (2, 0, 1));
        assert!(sleeps.is_empty());
    }

    #[test]
    fn escalation_kills_when_stop_ok_but_core_still_alive() {
        // TS `!stopRes || (await isAlive())`: stop true but alive true still fires the kill
        let (ok, stops, _, port_kills, _) = run_escalation(vec![true, true], vec![true, false], None);
        assert!(ok);
        assert_eq!((stops, port_kills), (2, 1));
    }

    #[test]
    fn escalation_owned_pid_killed_before_port_kill() {
        let (ok, _, killed, port_kills, _) = run_escalation(vec![false, true], vec![false], Some(4242));
        assert!(ok);
        assert_eq!(killed, [4242]); // rung 2 before rung 3 (lsof)
        assert_eq!(port_kills, 1);
    }

    #[test]
    fn escalation_recovers_via_retry_loop_with_ts_backoff() {
        // stop fails twice (kill after the first), retry loop sleeps TS
        // 500*(0+2) then stop succeeds; alive checked once (loop condition,
        // short-circuited away while stop_res is false)
        let (ok, stops, _, port_kills, sleeps) =
            run_escalation(vec![false, false, true], vec![false], None);
        assert!(ok);
        assert_eq!((stops, port_kills), (3, 1));
        assert_eq!(sleeps, [Duration::from_millis(1000)]);
    }

    #[test]
    fn escalation_gives_up_after_bounded_retries() {
        // everything fails: 1 + 1 + 4 stops (TS i>3 break), TS backoffs
        // 500*(i+2) = 1000,1500,2000,2500 ms; one final alive check (the
        // loop condition short-circuits on !stop_res) -> Err path
        let (ok, stops, _, port_kills, sleeps) =
            run_escalation(vec![false; 6], vec![true], None);
        assert!(!ok, "must report failure so start_core errors, not spawn over a live port");
        assert_eq!((stops, port_kills), (6, 1));
        assert_eq!(
            sleeps,
            [1000, 1500, 2000, 2500].map(|ms| Duration::from_millis(ms))
        );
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

    #[test]
    fn sidecar_env_carries_home_and_xdg_only() {
        let vars = |key: &str| match key {
            "HOME" => Some(OsString::from("/tmp/opencode/envk-sandbox")),
            "USERPROFILE" => Some(OsString::from("C:\\Users\\envk")),
            "APPDATA" => Some(OsString::from("C:\\Users\\envk\\AppData\\Roaming")),
            "XDG_CONFIG_HOME" => Some(OsString::from("/tmp/opencode/envk-sandbox/.config")),
            "XDG_DATA_HOME" => Some(OsString::from("/tmp/opencode/envk-sandbox/.local/share")),
            "PATH" => Some(OsString::from("/usr/bin")),
            _ => None,
        };
        let env = sidecar_env_from(vars);
        assert_eq!(env[0], ("LOG_REQUESTS".to_string(), "1".to_string()));
        let get = |key: &str| env.iter().find(|(k, _)| k == key).map(|(_, v)| v.as_str());
        assert_eq!(get("HOME"), Some("/tmp/opencode/envk-sandbox"));
        // Windows launches: USERPROFILE/APPDATA are carried even when HOME
        // exists (harmless on unix; required on Windows).
        assert_eq!(get("USERPROFILE"), Some("C:\\Users\\envk"));
        assert_eq!(get("APPDATA"), Some("C:\\Users\\envk\\AppData\\Roaming"));
        assert_eq!(
            get("XDG_CONFIG_HOME"),
            Some("/tmp/opencode/envk-sandbox/.config")
        );
        assert_eq!(
            get("XDG_DATA_HOME"),
            Some("/tmp/opencode/envk-sandbox/.local/share")
        );
        // The environment replacement is kept: PATH and anything else is not
        // forwarded, matching the TS `env` option.
        assert_eq!(get("PATH"), None);
    }

    #[test]
    fn sidecar_env_skips_empty_or_missing_vars() {
        let vars = |key: &str| match key {
            "HOME" => Some(OsString::new()),
            _ => None,
        };
        let env = sidecar_env_from(vars);
        assert_eq!(env, vec![("LOG_REQUESTS".to_string(), "1".to_string())]);
    }

    #[cfg(debug_assertions)]
    #[test]
    fn sidecar_env_dev_build_carries_parity_ca() {
        let vars = |key: &str| match key {
            "SSL_CERT_FILE" => Some(OsString::from("/tmp/opencode/rootCA.pem")),
            "SSL_CERT_DIR" => Some(OsString::from("/tmp/opencode/certs")),
            _ => None,
        };
        let env = sidecar_env_from(vars);
        assert!(env.contains(&(
            "SSL_CERT_FILE".to_string(),
            "/tmp/opencode/rootCA.pem".to_string()
        )));
        assert!(env.contains(&(
            "SSL_CERT_DIR".to_string(),
            "/tmp/opencode/certs".to_string()
        )));
    }

    #[test]
    fn sidecar_spawn_requires_home() {
        let env = sidecar_env_from(|_| None);
        let err = require_sidecar_home(&env).unwrap_err();
        assert!(err.contains("HOME"), "unexpected error: {err}");

        // Fail closed only when neither variable resolves a home.
        let empty = vec![
            ("HOME".to_string(), String::new()),
            ("USERPROFILE".to_string(), String::new()),
        ];
        assert!(require_sidecar_home(&empty).is_err());

        let present = vec![("HOME".to_string(), "/tmp/opencode/envk-home".to_string())];
        assert_eq!(
            require_sidecar_home(&present).unwrap(),
            "/tmp/opencode/envk-home"
        );

        // A normal Windows launch has no HOME but does have USERPROFILE.
        let windows = vec![(
            "USERPROFILE".to_string(),
            "C:\\Users\\envk".to_string(),
        )];
        assert_eq!(
            require_sidecar_home(&windows).unwrap(),
            "C:\\Users\\envk"
        );

        // HOME wins when both exist (unix sandbox on a Windows-like env).
        let both = vec![
            ("USERPROFILE".to_string(), "C:\\Users\\envk".to_string()),
            ("HOME".to_string(), "/tmp/opencode/envk-home".to_string()),
        ];
        assert_eq!(
            require_sidecar_home(&both).unwrap(),
            "/tmp/opencode/envk-home"
        );
    }
}
