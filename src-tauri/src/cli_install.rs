//! Installed-vs-bundled version check + offline install of the CLI and
//! envk-source, ported from `public/app/client/electron/src/cli_tools.ts`.
//! Startup wiring (5.4) builds on this module; the check
//! itself is pure — `check_status` takes candidate paths, the bundled version,
//! and injectable `exists` / `read_version` closures (the 4.1/4.2 seam
//! pattern), so `cargo test` drives every verdict without a real filesystem
//! or process.
//!
//! TS semantics ported (cli_tools.ts line refs):
//! - Locating a binary is a fixed candidate-path check, not a PATH scan
//!   (`getBinPath`, :281-314): darwin/linux `/usr/local/bin`, win32
//!   `~/bin` (`getWindowsBin`, :463). The fork installs into `~/.local/bin`
//!   on every platform (matching the shell installers and the CLI
//!   self-upgrade) and keeps `~/bin` as a legacy candidate and cleanup
//!   source. The fork installs the `envk` /
//!   `envk-source` names; the TS-era `envkey` / `envkey-source` names are
//!   compatibility symlinks created beside each install (never overwriting a
//!   real file), so the TS `-v2` collision tier is not needed — the new
//!   names cannot collide with an upstream v1 install.
//! - Installed version: `"<bin>" --version`, output trimmed
//!   (`getCurrentVersion`, :316-334); a failed exec throws in the TS, here it
//!   becomes `Unknown`.
//! - Bundled version: the TS reads the CLI version from `cli/package.json` at
//!   build time (:14) and execs the bundled envkey-source binary (:143-152).
//!   Here both come from one source of truth: the `releases/*-version.txt`
//!   files that `scripts/release/fetch_sidecars.sh` pins the sidecar binaries
//!   against, embedded at compile time via `include_str!` — no hardcoded
//!   duplicate, no runtime file dependency.
//! - The TS compares installed vs bundled with string equality
//!   (`isBundledCliInstalled` :136-139, `isBundledEnvkeysourceInstalled`
//!   :141-162): anything unequal — including *newer* — triggers a reinstall of
//!   the bundled binary. Deliberate divergence (mirrors core_proc.rs's
//!   "newer running version: adopt"): installed newer than bundled is
//!   `Current`, never `Outdated` — we do not downgrade a user's install.
//!   Unparseable / failing `--version` is `Unknown` (the TS would reinstall
//!   over it); 5.4 decides what to do with `Unknown`.
//! - Divergence (controller ruling, replaces the TS first-existing
//!   `getBinPath` scan): with the fork's multi-dir model (system dir +
//!   `~/.local/bin` install target + legacy `~/bin`) first-existing spawns an
//!   unbounded family of Outdated→install→Outdated loops — a stale or v1
//!   candidate in the dir
//!   that wins the scan outranks the fresh install forever. `check_status`
//!   is version-major instead: `--version` on ALL existing candidates, the
//!   NEWEST decides the verdict, tie → earlier candidate (system dir first);
//!   unreadable candidates are skipped, all-unreadable → `Unknown`.
//!   Loop-class proof: the scenario tests (legacy-name heal, outdated system
//!   install, missing, current) each end with re-check =
//!   `Current` after one install.
//!
//! 5.2 adds the offline install path (`install_tool` / `install_bundled_tools`),
//! ported from the TS `install` (:337-461) + `copyExecFiles` (:466-599):
//! - Install trigger (binding): ONLY `Missing | Outdated` install. A
//!   `Current` verdict — including a *newer* installed version — and
//!   `Unknown` never touch the filesystem. Porting TS's `status != Current`
//!   would silently reintroduce the downgrade.
//! - Target dir: `~/.local/bin` on ALL platforms — matches the shell
//!   installers and the CLI self-upgrade's realignment (the TS used
//!   darwin/linux `/usr/local/bin`, which needs sudo for non-root users;
//!   older fork builds wrote `~/bin`). `candidate_paths` keeps
//!   `/usr/local/bin` first on unix so existing system installs still win,
//!   and includes the user bin dir and legacy `~/bin` so a completed install
//!   flips the next check to `Current` (no Missing→install→Missing loop) and
//!   a standalone install in `~/.local/bin` is seen. Installing a tool into
//!   `~/.local/bin` removes its legacy `~/bin` copies (the replacement must
//!   exist; symlink aliases must point back into `~/bin`).
//! - Compat aliases (replaces the TS v1-collision rule, `install`
//!   :353-362): after each install, `envkey` -> `envk` and
//!   `envkey-source` -> `envk-source` are created in the bin dir unless
//!   something already sits at the alias path (an upstream install is never
//!   overwritten) or the alias name already resolves on PATH.
//! - Copy: the TS rm-then-copies (:543-551), leaving a window where the
//!   final name is missing or half-written; here copy-to-temp-in-dir +
//!   chmod 0o755 + rename (brief atomicity). The TS sudo-prompt retry on
//!   permission denied (:495-530) has no Tauri port — the error surfaces to
//!   the caller (5.4 UI).
//! - `es` alias (:386-455): symlink `es` -> `envk-source` unless an `es`
//!   already resolves on PATH or exists in the bin dir; the Windows branch
//!   (sudo-prompt `mklink`, admin-gated in the TS) is a hard link here
//!   (no admin needed on NTFS).
//! - PATH handling: the TS edits no shell rc files and never touches PATH —
//!   no rc mutation here either; `path_guidance` returns guidance text when
//!   the bin dir is not on PATH and `install_bundled_tools` surfaces it
//!   (the user bin dir is commonly off PATH on unix and win32 alike — the TS
//!   never needed guidance because it installed to `/usr/local/bin`).
//! - Not ported: `envkey-keytar.node` copy (:482 — Electron CLI packaging
//!   artifact; the sidecar CLI is self-contained), shell autocomplete
//!   (:87-97, :196-220 — runs the installed CLI, writes shell rc; 5.4
//!   scope).
//!
//! 5.3 adds the signed download path (`download_and_install`): the TS
//! downloaded from the upstream `envkey-releases` S3 bucket, which is DEAD
//! (design Decision 3), so the base URL here is the fork's own release
//! storage (placeholder const + `ENVK_RELEASES_BASE_URL` override) with the
//! same `<project>/release_artifacts/<version>/` layout as
//! `scripts/release/fetch_sidecars.sh` mirrors, under the fork asset names
//! (`envk` / `envk-source`). The security property is the ORDERING — fetch asset + .minisig
//! into memory, verify the minisign signature against the trusted key list,
//! and only then extract and write the binary to the final path (the same
//! two-phase verify-then-install discipline as fetch_sidecars.sh and 2.2).
//! Every failure (missing .minisig, bad signature, untrusted or unparseable
//! key, tampered bytes) fails closed with the final path never created.
//!
//! 5.5 makes the trust list version-aware (`trusted_keys_for`): the fork key
//! (minisign-fork.pub) is trusted for every version, the upstream key only
//! for the pinned version the fork mirrors; the install.sh scripts carry the
//! same policy and no longer skip verification when minisign is absent.
//!
//! 5.4 wires the startup trigger (`startup_install_check`): the TS fires
//! `installMissingOrOutdatedCliTools` unawaited after window creation and
//! before core start (startup.ts:11, main.ts:77-85) — mirrored as a
//! background thread from `setup()` (lib.rs), so the window paint never
//! waits on it. `Unknown` verdicts are logged and skipped, never treated as
//! `Missing`. The TS `started/finished-cli-tools-install` webContents sends
//! have no UI handler (dead in the preload bridge) — log lines instead.
//! Dev-only `ENVK_CANDIDATE_DIRS` (debug builds) overrides the candidate
//! dirs so the no-CLI launch is provable on hosts with a real system
//! install. `run_version` gained a 5 s bound (5.1 minor).

use std::ffi::OsStr;
use std::path::{Path, PathBuf};
use std::time::Duration;

use serde_json::json;
use tauri::AppHandle;

use crate::bridge::desktop_log;
use crate::version::{version_is_older, version_tuple};

/// The two installable tools (TS `"cli" | "envkeysource"`, cli_tools.ts:232).
#[derive(Clone, Copy, PartialEq, Eq, Debug)]
pub enum Tool {
    Cli,
    EnvkeySource,
}

/// Per-tool verdict. The TS has no status enum (`true | {nextVersion,
/// currentVersion}`), so these names come from the task brief.
#[derive(PartialEq, Eq, Debug)]
pub enum Status {
    /// No binary at any candidate path (TS `getBinPath` -> `false`).
    Missing,
    /// Installed version is strictly older than bundled.
    Outdated { installed: String, bundled: String },
    /// Installed version equals (or is newer than) bundled.
    Current,
    /// Binary exists but `--version` failed or its output is unparseable
    /// (TS: exec error / garbage string that never equals bundled).
    Unknown { reason: String },
}

/// Bundled sidecar version — the single source of truth (see module docs):
/// the `releases/*-version.txt` files `fetch_sidecars.sh` pins against
/// (CLI 2.5.0, envkey-source 2.4.3), embedded at compile time.
pub fn bundled_version(tool: Tool) -> &'static str {
    let raw = match tool {
        Tool::Cli => include_str!("../../releases/cli/cli-version.txt"),
        Tool::EnvkeySource => include_str!("../../releases/envkeysource/envkeysource-version.txt"),
    };
    raw.trim()
}

/// Home directory (`USERPROFILE` first on Windows, `HOME` elsewhere).
fn home_dir() -> PathBuf {
    let home = if cfg!(windows) {
        std::env::var_os("USERPROFILE").or_else(|| std::env::var_os("HOME"))
    } else {
        std::env::var_os("HOME")
    };
    home.map_or_else(|| PathBuf::from("."), PathBuf::from)
}

/// User bin dir `~/.local/bin` — the shell installers' and the CLI
/// self-upgrade's default target on every platform (Windows:
/// `%USERPROFILE%\.local\bin`). Matching that default keeps one install
/// location, so the startup check sees a standalone CLI install and never
/// reinstalls bundled copies beside it.
fn user_bin_dir() -> PathBuf {
    home_dir().join(".local").join("bin")
}

/// Legacy user bin dir `~/bin` — where older desktop builds and installers
/// wrote the tools. Kept as a check candidate (a current or newer install
/// there still counts) and cleaned up once the tool is installed into
/// `user_bin_dir()`.
fn legacy_bin_dir() -> PathBuf {
    home_dir().join("bin")
}

/// Candidate dirs for the check. Dev-only override `ENVK_CANDIDATE_DIRS`
/// (colon-separated, `#[cfg(debug_assertions)]`): the 5.4 no-CLI-installed
/// launch cannot be proven on a host whose real `/usr/local/bin` has
/// envkey — point the override at an empty dir and the check sees
/// `Missing`. Production path unchanged.
fn candidate_dirs() -> Vec<PathBuf> {
    #[cfg(debug_assertions)]
    if let Some(dirs) = std::env::var_os("ENVK_CANDIDATE_DIRS") {
        return std::env::split_paths(&dirs).collect();
    }
    if cfg!(windows) {
        vec![user_bin_dir(), legacy_bin_dir()]
    } else {
        vec![
            PathBuf::from("/usr/local/bin"),
            user_bin_dir(),
            legacy_bin_dir(),
        ]
    }
}

/// Candidate locations (TS `getBinPath` :281-314 + `getWindowsBin` :463):
/// unix `/usr/local/bin`, then the user bin install target (`~/.local/bin`),
/// then the legacy `~/bin`; win32 `~/.local/bin` then `~/bin`. Since
/// `check_status` is version-major, this order is only the TIE-BREAK:
/// system dir first within each name tier (equal-version system installs
/// still win), `-v2` tier before the plain tier (TS :286-307).
pub fn candidate_paths(tool: Tool) -> Vec<PathBuf> {
    let dirs = candidate_dirs();
    let ext = if cfg!(windows) { ".exe" } else { "" };
    let names: Vec<String> = match tool {
        Tool::Cli => vec![format!("envk{ext}")],
        Tool::EnvkeySource => vec![format!("envk-source{ext}")],
    };
    names
        .iter()
        .flat_map(|name| dirs.iter().map(move |dir| dir.join(name)))
        .collect()
}

/// Pure decision (the injectable seam): version-major over ALL existing
/// candidates (controller ruling — replaces the TS first-existing
/// `getBinPath` scan, see module docs: first-existing + two-dir install
/// spawns reinstall loops). Each existing candidate's `--version` is read;
/// the NEWEST decides the verdict, ties keep the earlier candidate (system
/// dir first). Candidates whose `--version` fails or is unparseable are
/// skipped — a broken sibling must not sink the check — and only if NO
/// existing candidate answers does the verdict become `Unknown`.
/// Newest < bundled → `Outdated`; newest >= bundled → `Current` (never
/// downgrade). No FS or process access — production wires the real ones in
/// `check_tool`.
pub fn check_status(
    candidates: &[PathBuf],
    bundled: &str,
    mut exists: impl FnMut(&Path) -> bool,
    mut read_version: impl FnMut(&Path) -> Result<String, String>,
) -> Status {
    let mut newest: Option<(PathBuf, String)> = None;
    let mut unreadable: Vec<String> = Vec::new();
    let mut any_existing = false;
    for bin in candidates {
        if !exists(bin) {
            continue;
        }
        any_existing = true;
        let version = match read_version(bin) {
            Ok(version) => version,
            Err(err) => {
                unreadable.push(format!("`{}` --version failed: {err}", bin.display()));
                continue;
            }
        };
        if version_tuple(&version).is_none() {
            unreadable.push(format!(
                "unparseable `--version` output {version:?} from {}",
                bin.display()
            ));
            continue;
        }
        // strictly newer wins; a tie keeps the earlier candidate
        let replace = match &newest {
            None => true,
            Some((_, best)) => version_is_older(best, &version),
        };
        if replace {
            newest = Some((bin.clone(), version));
        }
    }
    if !any_existing {
        return Status::Missing;
    }
    let Some((_, installed)) = newest else {
        return Status::Unknown {
            reason: unreadable.join("; "),
        };
    };
    if version_is_older(&installed, bundled) {
        return Status::Outdated {
            installed,
            bundled: bundled.to_string(),
        };
    }
    Status::Current
}

/// Production entry point for 5.4: real filesystem + real `--version` exec.
pub fn check_tool(tool: Tool) -> Status {
    check_status(
        &candidate_paths(tool),
        bundled_version(tool),
        |path| path.exists(),
        run_version,
    )
}

/// Bounded wait for `--version` (5.1 minor closed here: the 5.4 startup
/// check runs on a background thread, and an unbounded exec could park it
/// forever). Same deadline shape as `core_proc::bundled_version`.
const VERSION_TIMEOUT: Duration = Duration::from_secs(5);

/// TS `getCurrentVersion` (:316-334): `"<bin>" --version`, trimmed stdout;
/// non-zero exit is an error. Bounded by `VERSION_TIMEOUT` (the TS `exec`
/// has no timeout — a hung candidate binary would otherwise hang the
/// startup check thread).
fn run_version(bin: &Path) -> Result<String, String> {
    let mut child = std::process::Command::new(bin)
        .arg("--version")
        .stdout(std::process::Stdio::piped())
        .stderr(std::process::Stdio::null())
        .spawn()
        .map_err(|err| err.to_string())?;
    let stdout = child.stdout.take();
    let child = std::sync::Arc::new(std::sync::Mutex::new(child));
    let (tx, rx) = std::sync::mpsc::channel();
    let worker_child = child.clone();
    std::thread::spawn(move || {
        // read_to_end first (no lock held): a hung child blocks here, and
        // the timeout path can still reach the child through the mutex.
        let mut buf = Vec::new();
        if let Some(mut stdout) = stdout {
            let _ = std::io::Read::read_to_end(&mut stdout, &mut buf);
        }
        let status = worker_child
            .lock()
            .map_err(|_| "version worker lock poisoned".to_string())
            .and_then(|mut child| child.wait().map_err(|err| err.to_string()));
        let _ = tx.send((buf, status));
    });
    match rx.recv_timeout(VERSION_TIMEOUT) {
        Ok((buf, Ok(status))) if status.success() => {
            Ok(String::from_utf8_lossy(&buf).trim().to_string())
        }
        Ok((_, Ok(status))) => Err(format!("exited with {status}")),
        Ok((_, Err(err))) => Err(err),
        Err(_) => {
            // kill so the worker's read unblocks and the child is reaped;
            // try_lock so the caller is bounded even if the worker holds it
            if let Ok(mut child) = child.try_lock() {
                let _ = child.kill();
            }
            Err(format!("`--version` timed out ({}s)", VERSION_TIMEOUT.as_secs()))
        }
    }
}

/// Tauri sidecar stem — the `externalBin` names in tauri.conf.json.
fn sidecar_stem(tool: Tool) -> &'static str {
    match tool {
        Tool::Cli => "envk-cli",
        Tool::EnvkeySource => "envk-source",
    }
}

/// Rust target triple for sidecar file names — the same five triples
/// `fetch_sidecars.sh` accepts (its case list is the authority).
fn target_triple() -> Option<&'static str> {
    if cfg!(all(target_os = "linux", target_arch = "x86_64")) {
        Some("x86_64-unknown-linux-gnu")
    } else if cfg!(all(target_os = "linux", target_arch = "aarch64")) {
        Some("aarch64-unknown-linux-gnu")
    } else if cfg!(all(target_os = "macos", target_arch = "x86_64")) {
        Some("x86_64-apple-darwin")
    } else if cfg!(all(target_os = "macos", target_arch = "aarch64")) {
        Some("aarch64-apple-darwin")
    } else if cfg!(all(target_os = "windows", target_arch = "x86_64")) {
        Some("x86_64-pc-windows-msvc")
    } else {
        None
    }
}

/// Bundled sidecar file names for a tool, in resolution order. Tauri strips
/// the target triple from `externalBin` files when it packages them, so a
/// packaged build ships the bare `envkey-cli[.exe]`; `tauri dev` and the
/// `binaries/` staging dir keep the triple-suffixed name.
fn sidecar_names(tool: Tool, triple: &str) -> [String; 2] {
    let ext = if cfg!(windows) { ".exe" } else { "" };
    [
        format!("{}{ext}", sidecar_stem(tool)),
        format!("{}-{triple}{ext}", sidecar_stem(tool)),
    ]
}

/// Bundled sidecar source for a tool, resolved in order:
/// 1. next to the running exe, packaged bare name then dev triple name —
///    packaged builds (Tauri `externalBin` sidecars are bundled beside the
///    main binary, triple stripped) and `tauri dev` (the CLI copies the
///    triple-named file into `target/debug`);
/// 2. `src-tauri/binaries/` via compile-time `CARGO_MANIFEST_DIR` — plain
///    `cargo test` / `cargo run` from the source tree (triple name, and the
///    bare name if someone staged one).
/// `None` when the host triple is unsupported or the file is absent.
pub fn sidecar_path(tool: Tool) -> Option<PathBuf> {
    let triple = target_triple()?;
    let exe_dir = std::env::current_exe()
        .ok()
        .and_then(|exe| exe.parent().map(Path::to_path_buf));
    let dev_dir = Path::new(env!("CARGO_MANIFEST_DIR")).join("binaries");
    sidecar_path_in(exe_dir.as_deref(), &dev_dir, tool, triple)
}

/// Injectible core of [`sidecar_path`] (hermetic tests).
fn sidecar_path_in(
    exe_dir: Option<&Path>,
    dev_dir: &Path,
    tool: Tool,
    triple: &str,
) -> Option<PathBuf> {
    let names = sidecar_names(tool, triple);
    for dir in exe_dir.into_iter().chain(std::iter::once(dev_dir)) {
        for name in &names {
            let candidate = dir.join(name);
            if candidate.exists() {
                return Some(candidate);
            }
        }
    }
    None
}

/// Install target dir — `~/.local/bin` on all platforms, matching the shell
/// installers and the CLI self-upgrade (no sudo dependency). Always among
/// the `candidate_paths` check locations, so a completed install flips the
/// next check to `Current`.
pub fn install_bin_dir() -> PathBuf {
    user_bin_dir()
}

/// Installed file name — the fork's brand. The TS-era names live on as
/// compat aliases beside the install (see [`alias_name`]).
pub fn install_name(tool: Tool) -> String {
    let ext = if cfg!(windows) { ".exe" } else { "" };
    match tool {
        Tool::Cli => format!("envk{ext}"),
        Tool::EnvkeySource => format!("envk-source{ext}"),
    }
}

/// Compat alias created beside each install so existing muscle memory and
/// scripts (`envkey`, `envkey-source`) keep resolving to the fork binary.
pub fn alias_name(tool: Tool) -> String {
    let ext = if cfg!(windows) { ".exe" } else { "" };
    match tool {
        Tool::Cli => format!("envkey{ext}"),
        Tool::EnvkeySource => format!("envkey-source{ext}"),
    }
}

/// Atomic-enough copy (brief): copy to a temp name in the target dir, chmod
/// 0o755 (unix; on windows the `.exe` name is what makes it runnable, as in
/// the TS), rename over the final name — a half-written binary never sits at
/// the final path. rename also replaces a *running* binary on unix (old
/// inode lives for existing holders), where the TS rm-then-copy would fail
/// or leave a gap.
fn install_binary(source: &Path, target: &Path) -> Result<(), String> {
    // rename over a failed/partial copy would promote a half-written binary
    install_from_temp(target, |tmp| {
        std::fs::copy(source, tmp)
            .map(|_| ())
            .map_err(|e| format!("copy {} -> {}: {e}", source.display(), tmp.display()))
    })
}

/// The shared write discipline (5.2 sidecar copy, 5.3 verified bytes):
/// write to a temp name in the target dir, chmod 0o755, rename over the
/// final name; on failure the temp is removed and the final path is never
/// created. This is what lets the 5.3 rejection tests assert "nothing
/// written outside temp".
fn install_from_temp(
    target: &Path,
    write_tmp: impl FnOnce(&Path) -> Result<(), String>,
) -> Result<(), String> {
    let dir = target
        .parent()
        .filter(|d| !d.as_os_str().is_empty())
        .ok_or_else(|| format!("no parent dir for {}", target.display()))?;
    std::fs::create_dir_all(dir).map_err(|e| format!("mkdir {}: {e}", dir.display()))?;
    let tmp = dir.join(format!(
        "{}.tmp-{}",
        target.file_name().unwrap_or_default().to_string_lossy(),
        std::process::id()
    ));
    let result = write_tmp(&tmp).and_then(|_| {
        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            std::fs::set_permissions(&tmp, std::fs::Permissions::from_mode(0o755))
                .map_err(|e| format!("chmod +x {}: {e}", tmp.display()))?;
        }
        std::fs::rename(&tmp, target)
            .map_err(|e| format!("rename {} -> {}: {e}", tmp.display(), target.display()))
    });
    if result.is_err() {
        let _ = std::fs::remove_file(&tmp);
    }
    result
}

/// Install one tool from its bundled sidecar into `bin_dir`, honoring the
/// 5.1 verdict: ONLY `Missing | Outdated` install (binding rule — `Current`,
/// including a newer installed version, and `Unknown` never touch the
/// filesystem; 5.4 decides what to do with `Unknown`). Returns the installed
/// path, or `None` when no install was needed.
pub fn install_tool(tool: Tool, status: &Status, bin_dir: &Path) -> Result<Option<PathBuf>, String> {
    install_tool_scanned(tool, status, bin_dir, std::env::var_os("PATH").as_deref())
}

/// Seam form (hermetic tests): `path_var` is injected so alias creation
/// never depends on the host PATH.
fn install_tool_scanned(
    tool: Tool,
    status: &Status,
    bin_dir: &Path,
    path_var: Option<&OsStr>,
) -> Result<Option<PathBuf>, String> {
    match status {
        Status::Missing | Status::Outdated { .. } => {}
        Status::Current | Status::Unknown { .. } => return Ok(None),
    }
    let source = sidecar_path(tool).ok_or_else(|| {
        format!(
            "bundled sidecar for {tool:?} not found (target triple {:?})",
            target_triple()
        )
    })?;
    let target = bin_dir.join(install_name(tool));
    install_binary(&source, &target)?;
    println!("[envk] installed {} -> {}", source.display(), target.display());
    install_alias(bin_dir, &alias_name(tool), &install_name(tool), path_var);
    if tool == Tool::EnvkeySource {
        install_alias(bin_dir, "es", "envk-source", path_var);
    }
    Ok(Some(target))
}

/// Canonical path as a comparable string (symlinks resolved; lowercased on
/// Windows so case variants compare equal). `None` when the path is missing.
fn canon_path(path: &Path) -> Option<String> {
    let resolved = std::fs::canonicalize(path).ok()?;
    let s = resolved.to_string_lossy().into_owned();
    Some(if cfg!(windows) { s.to_lowercase() } else { s })
}

/// True when both paths resolve to the same file (guards deleting the file
/// the installer just wrote when directories are spellings of each other).
fn same_path(a: &Path, b: &Path) -> bool {
    match (canon_path(a), canon_path(b)) {
        (Some(ca), Some(cb)) => ca == cb,
        _ => false,
    }
}

/// True when `link` is a symlink whose immediate target lives in `dir`
/// (the envkey -> envk compat alias). A symlink pointing elsewhere is not
/// ours and is left alone.
fn symlink_points_within(link: &Path, dir: &Path) -> bool {
    let Ok(target) = std::fs::read_link(link) else {
        return false;
    };
    let target = if target.is_absolute() {
        target
    } else {
        link.parent().unwrap_or(Path::new(".")).join(target)
    };
    let target_dir = target.parent().unwrap_or(Path::new(""));
    match (canon_path(target_dir), canon_path(dir)) {
        (Some(a), Some(b)) => a == b,
        _ => false,
    }
}

/// Remove the copies of `tool` an older desktop build or installer left in
/// the legacy `~/bin` once the tool is installed in `current_dir`
/// (`~/.local/bin`). Requires the tool's replacement to already exist in
/// `current_dir`; per file: only regular files or symlinks, never a
/// directory; a real file only when a distinct replacement of the same name
/// exists (same-file guard), and a symlink only when it points back into the
/// legacy dir. Returns the removed paths.
fn cleanup_legacy_tool_in(legacy: &Path, current_dir: &Path, tool: Tool) -> Vec<PathBuf> {
    let Some(legacy_canon) = canon_path(legacy) else {
        return Vec::new();
    };
    if Some(legacy_canon) == canon_path(current_dir) {
        return Vec::new();
    }
    let ext = if cfg!(windows) { ".exe" } else { "" };
    let names: Vec<String> = match tool {
        Tool::Cli => vec![install_name(tool), alias_name(tool)],
        Tool::EnvkeySource => vec![
            install_name(tool),
            alias_name(tool),
            format!("es{ext}"),
        ],
    };
    let mut removed = Vec::new();
    // Never touch legacy files unless the tool's replacement is already in
    // the new dir — otherwise the legacy copy may be the only one.
    if std::fs::symlink_metadata(current_dir.join(install_name(tool))).is_err() {
        return removed;
    }
    for name in names {
        let old = legacy.join(&name);
        let Ok(meta) = std::fs::symlink_metadata(&old) else {
            continue;
        };
        if meta.is_dir() {
            continue;
        }
        if meta.file_type().is_symlink() {
            // A compat alias is ours only when it points back into the
            // legacy dir (envkey -> envk); anything else is left alone.
            if !symlink_points_within(&old, legacy) {
                continue;
            }
        } else {
            // A real file: only when a distinct replacement exists in the
            // new dir (same-file guard for directory aliases/spellings).
            let new = current_dir.join(&name);
            if std::fs::symlink_metadata(&new).is_err() || same_path(&old, &new) {
                continue;
            }
        }
        match std::fs::remove_file(&old) {
            Ok(()) => {
                println!("[envk] removed legacy install {}", old.display());
                removed.push(old);
            }
            Err(err) => eprintln!(
                "[envk] could not remove legacy install {}: {err}",
                old.display()
            ),
        }
    }
    removed
}

/// [`cleanup_legacy_tool_in`] against the real `~/bin` legacy dir.
fn cleanup_legacy_tool(tool: Tool, current_dir: &Path) -> Vec<PathBuf> {
    cleanup_legacy_tool_in(&legacy_bin_dir(), current_dir, tool)
}

/// Port of TS `which("es")` (:390-398): does `name` resolve to a runnable
/// file on `path_var`? (Windows mirrors `which`'s PATHEXT handling with the
/// common executable extensions.)
fn command_on_path(name: &str, path_var: Option<&OsStr>) -> bool {
    let exts: &[&str] = if cfg!(windows) {
        &["", ".exe", ".cmd", ".bat", ".com"]
    } else {
        &[""]
    };
    std::env::split_paths(path_var.unwrap_or_default()).any(|dir| {
        exts.iter()
            .any(|ext| is_executable(&dir.join(format!("{name}{ext}"))))
    })
}

#[cfg(unix)]
fn is_executable(path: &Path) -> bool {
    use std::os::unix::fs::PermissionsExt;
    path.metadata()
        .is_ok_and(|m| m.is_file() && m.permissions().mode() & 0o111 != 0)
}

#[cfg(not(unix))]
fn is_executable(path: &Path) -> bool {
    path.is_file()
}

/// Compat alias creation (generalizes the TS `es` alias, :386-455): link
/// `bin_dir/link_name` -> `bin_dir/target_name` unless something already
/// sits at the link path (an upstream install is never overwritten), the
/// name already resolves on PATH, or the target is missing (no dangling
/// link). Failures are logged and non-fatal — aliases are convenience.
fn install_alias(
    bin_dir: &Path,
    link_name: &str,
    target_name: &str,
    path_var: Option<&OsStr>,
) -> Option<PathBuf> {
    let link = bin_dir.join(link_name);
    let target = bin_dir.join(target_name);
    if std::fs::symlink_metadata(&link).is_ok()
        || command_on_path(link_name, path_var)
        || !target.exists()
    {
        return None;
    }
    make_link(&target, &link)
}

#[cfg(unix)]
fn make_link(target: &Path, link: &Path) -> Option<PathBuf> {
    match std::os::unix::fs::symlink(target, link) {
        Ok(()) => Some(link.to_path_buf()),
        // TS logs and continues (aliases are a convenience)
        Err(err) => {
            eprintln!("[envk] `{}` link creation failed: {err}", link.display());
            None
        }
    }
}

// WINDOWS BRANCH (host cannot test windows): the TS created `es` with
// `mklink` through sudo-prompt (:410-446) because Windows symlinks need
// administrator rights. Hard links need no admin on NTFS, so they replace
// the symlink here; a hard link also survives moving the bin dir but does
// not track a replaced target (install rewrites the target atomically, so a
// stale alias is possible until the next version bump — acceptable for a
// compat shim).
#[cfg(not(unix))]
fn make_link(target: &Path, link: &Path) -> Option<PathBuf> {
    match std::fs::hard_link(target, link) {
        Ok(()) => Some(link.to_path_buf()),
        Err(err) => {
            eprintln!("[envk] `{}` link creation failed: {err}", link.display());
            None
        }
    }
}

/// PATH handling (brief: "mirror the TS"). The TS edits no shell rc files
/// and never touches PATH: it installed to `/usr/local/bin` (already on
/// every shell's PATH), so it needed no guidance. The fork installs to
/// `~/.local/bin` (usually already added by the distro's `~/.profile`, but
/// not everywhere) — so: no rc mutation anywhere, and when the install dir
/// is not on `path_var`, return guidance text for the user.
pub fn path_guidance(bin_dir: &Path, path_var: Option<&OsStr>) -> Option<String> {
    let on_path = std::env::split_paths(path_var.unwrap_or_default()).any(|p| p == bin_dir);
    (!on_path).then(|| {
        if cfg!(windows) {
            format!(
                "Add {} to your PATH (System > Environment Variables) to use `envk` in new terminals.",
                bin_dir.display()
            )
        } else {
            format!(
                "Add {} to your PATH to use `envk` in new terminals.",
                bin_dir.display()
            )
        }
    })
}

/// What `install_bundled_tools` did.
#[derive(Debug)]
pub struct InstallOutcome {
    /// Binaries written this run (empty when everything was `Current`).
    pub installed: Vec<PathBuf>,
    /// Set when something was installed and the bin dir is not on PATH —
    /// text for the UI (`~/.local/bin` is usually on PATH, but not always;
    /// the TS never needed this because it installed to `/usr/local/bin`).
    pub path_guidance: Option<String>,
}

/// Startup entry point for 5.4: install each tool whose 5.1 verdict says
/// so, entirely from the bundled sidecars (offline). The TS wraps this in
/// `started-cli-tools-install` / `finished-cli-tools-install` emits
/// (:65, :86) — that is the 5.4 wiring's job, not this function's.
pub fn install_bundled_tools(
    cli: &Status,
    envkeysource: &Status,
) -> Result<InstallOutcome, String> {
    let bin_dir = install_bin_dir();
    let mut installed = Vec::new();
    for (tool, status) in [(Tool::Cli, cli), (Tool::EnvkeySource, envkeysource)] {
        if let Some(path) = install_tool(tool, status, &bin_dir)? {
            // A fresh install into ~/.local/bin retires the same tool's
            // legacy ~/bin copies (old desktop/installer location). Only
            // the tools just installed are cleaned: a current/newer tool
            // still living in ~/bin is left alone (verdict Current never
            // touches the filesystem).
            if canon_path(&bin_dir) == canon_path(&user_bin_dir()) {
                cleanup_legacy_tool(tool, &bin_dir);
            }
            installed.push(path);
        }
    }
    // guidance only matters right after a write into a dir the user's
    // terminals cannot see yet
    let path_guidance = (!installed.is_empty())
        .then(|| path_guidance(&bin_dir, std::env::var_os("PATH").as_deref()))
        .flatten();
    if let Some(text) = &path_guidance {
        println!("[envk] {text}");
    }
    Ok(InstallOutcome {
        installed,
        path_guidance,
    })
}

// ---- startup trigger (5.4) ----

/// Separable trigger decision: install ONLY on `Missing | Outdated`.
/// `Unknown` is logged and skipped — never treated as `Missing` (5.1
/// deferred this policy to 5.4); `Current` never touches the filesystem
/// (5.2 binding rule). Mirrors `install_tool`'s gate, which stays the
/// enforcement point; this is the caller's decision + logging input.
pub fn should_install(status: &Status) -> bool {
    matches!(status, Status::Missing | Status::Outdated { .. })
}

fn tool_name(tool: Tool) -> &'static str {
    match tool {
        Tool::Cli => "envk",
        Tool::EnvkeySource => "envk-source",
    }
}

fn log_verdict(app: &AppHandle, tool: Tool, status: &Status) {
    let name = tool_name(tool);
    let msg = match status {
        Status::Missing => format!("CLI check: {name} missing"),
        Status::Current => format!("CLI check: {name} current"),
        Status::Outdated { installed, bundled } => {
            format!("CLI check: {name} outdated (installed {installed} < bundled {bundled})")
        }
        Status::Unknown { reason } => format!(
            "CLI check: {name} status Unknown ({reason}) — skipping install (Unknown is never treated as Missing)"
        ),
    };
    desktop_log(app, &msg, None);
}

/// 5.4 startup trigger — port of `installMissingOrOutdatedCliTools`
/// (cli_tools.ts:23-105). The TS fires it UNAWAITED from `startup()`
/// (startup.ts:11) right after `createWindow` (main.ts:77-79) and before
/// `startCore`, so the window paint never waits on it; the fork mirrors the
/// timing with a `std::thread::spawn` from `setup()` (lib.rs). The TS runs
/// its checks via `Promise.all`; sequential here — same background-thread
/// non-blocking property, fewer moving parts.
///
/// TS UI messages: the `started-cli-tools-install` /
/// `finished-cli-tools-install` webContents sends (:65, :86) have NO
/// handler in the preload bridge or the UI (dead sends) — the fork logs
/// the substantive lines instead; the substantive TS log lines are kept
/// verbatim. Autocomplete (`installCliAutocomplete`, :87-97) is not ported
/// (writes shell rc files; out of the 5.4 brief).
pub fn startup_install_check(app: &AppHandle) {
    let cli = check_tool(Tool::Cli);
    let envkeysource = check_tool(Tool::EnvkeySource);
    log_verdict(app, Tool::Cli, &cli);
    log_verdict(app, Tool::EnvkeySource, &envkeysource);

    if !should_install(&cli) && !should_install(&envkeysource) {
        desktop_log(app, "CLI tools already installed", None); // TS :103
        return;
    }
    desktop_log(
        app,
        "CLI and/or envk-source either not installed or not on latest version. \
         Installation/update will be attempted in background now.",
        None,
    ); // TS :67-69
    match install_bundled_tools(&cli, &envkeysource) {
        Ok(outcome) => {
            desktop_log(
                app,
                "CLI tools were installed on startup", // TS :84
                Some(&json!({ "installed": outcome.installed })),
            );
            // 5.2 carry-forward: surface PATH guidance in the app log
            if let Some(guidance) = &outcome.path_guidance {
                desktop_log(app, guidance, None);
            }
        }
        Err(err) => {
            desktop_log(app, "CLI tools failed to install on startup", Some(&json!({ "err": err }))); // TS :100
        }
    }
}

// ---- download (5.3): signed artifact path ----

/// Placeholder for the fork's own release storage — the upstream
/// `envkey-releases` S3 bucket is dead (design Decision 3).
/// TODO(5.5): point at the real fork bucket once it exists.
const DEFAULT_RELEASES_BASE_URL: &str = "https://envk-releases.example/";

/// Base-URL override (tests / mirrors), mirroring fetch_sidecars.sh's
/// `ENVKEY_ARTIFACTS_DIR` escape hatch. Verification cannot be skipped.
pub const RELEASES_BASE_URL_ENV: &str = "ENVK_RELEASES_BASE_URL";

fn releases_base_url() -> String {
    let mut base = std::env::var(RELEASES_BASE_URL_ENV)
        .unwrap_or_else(|_| DEFAULT_RELEASES_BASE_URL.to_string());
    if !base.ends_with('/') {
        base.push('/');
    }
    base
}

/// Go `GOOS_GOARCH` suffix in the upstream asset names — the same five-entry
/// case list as fetch_sidecars.sh (its case list is the authority).
fn go_platform() -> Option<&'static str> {
    if cfg!(all(target_os = "linux", target_arch = "x86_64")) {
        Some("linux_amd64")
    } else if cfg!(all(target_os = "linux", target_arch = "aarch64")) {
        Some("linux_arm64")
    } else if cfg!(all(target_os = "macos", target_arch = "x86_64")) {
        Some("darwin_amd64")
    } else if cfg!(all(target_os = "macos", target_arch = "aarch64")) {
        Some("darwin_arm64")
    } else if cfg!(all(target_os = "windows", target_arch = "x86_64")) {
        Some("windows_amd64")
    } else {
        None
    }
}

/// Storage layout (mirrors fetch_sidecars.sh):
/// `<base>/<project>/release_artifacts/<version>/<asset>` + `<asset>.minisig`.
/// `base = ""` yields the base-relative path (used by tests as a URL suffix).
fn artifact_urls_with_base(base: &str, tool: Tool, version: &str) -> Option<(String, String)> {
    let go = go_platform()?;
    let (project, stem) = match tool {
        Tool::Cli => ("cli", "envk"),
        Tool::EnvkeySource => ("source", "envk-source"),
    };
    let asset = format!("{stem}_{version}_{go}.tar.gz");
    let url = format!("{base}{project}/release_artifacts/{version}/{asset}");
    Some((url.clone(), format!("{url}.minisig")))
}

/// Asset + signature URLs against the configured base URL (env override or
/// the placeholder default). `None` on an unsupported target triple.
pub fn artifact_urls(tool: Tool, version: &str) -> Option<(String, String)> {
    artifact_urls_with_base(&releases_base_url(), tool, version)
}

/// The fork's minisign public key (`minisign-fork.pub` at the repo root;
/// the secret lives outside the repo — CI secret store once it exists).
/// Trusted for every artifact the fork publishes.
const FORK_PUBLIC_KEY: &str = include_str!("../../minisign-fork.pub");

/// The upstream EnvKey key (`minisign.pub` at the repo root). Trusted ONLY
/// for the pinned version the fork mirrors — those artifacts predate the
/// fork key (5.5 trust policy).
const UPSTREAM_PUBLIC_KEY: &str = include_str!("../../minisign.pub");

/// Version-aware trust policy (5.5): pinned version → `[fork, upstream]`,
/// any other version → `[fork]` — an upstream-signed artifact for a version
/// the fork did not mirror is rejected. Key material is parameters so the
/// policy is testable with throwaway stand-in keys (the real secret is never
/// used in tests).
fn trusted_keys_for_version<'a>(
    version: &str,
    pinned: &str,
    fork: &'a str,
    upstream: &'a str,
) -> Vec<&'a str> {
    if version == pinned {
        vec![fork, upstream]
    } else {
        vec![fork]
    }
}

/// Keys trusted for `tool`'s `version` artifact signature (minisign.pub
/// file contents, any-of). `pinned` is `bundled_version` — the version
/// `fetch_sidecars.sh` mirrors from upstream (CLI 2.5.0, envkey-source 2.4.3).
pub fn trusted_keys_for(tool: Tool, version: &str) -> Vec<&'static str> {
    trusted_keys_for_version(
        version,
        bundled_version(tool),
        FORK_PUBLIC_KEY,
        UPSTREAM_PUBLIC_KEY,
    )
}

/// Verify `bytes` against `minisig` (the text of an `<asset>.minisig` file)
/// using any key in `trusted_keys` (full minisign.pub contents or a bare
/// base64 key line). Fail closed: an unparseable key or signature is an
/// Err, never a skip.
pub fn verify_artifact(
    bytes: &[u8],
    minisig: &str,
    trusted_keys: &[impl AsRef<str>],
) -> Result<(), String> {
    use minisign_verify::{PublicKey, Signature};
    let signature = Signature::decode(minisig).map_err(|e| format!("cannot parse .minisig: {e}"))?;
    for key in trusted_keys {
        // accept a full minisign.pub (comment + key line) or a bare line
        let line = key
            .as_ref()
            .lines()
            .rev()
            .map(str::trim)
            .find(|l| !l.is_empty() && !l.starts_with("untrusted comment"))
            .ok_or_else(|| "trusted key entry contains no key line".to_string())?;
        let public = PublicKey::from_base64(line)
            .map_err(|e| format!("unparseable trusted key {line:?}: {e}"))?;
        if public.verify(bytes, &signature, false).is_ok() {
            return Ok(());
        }
    }
    Err(format!(
        "signature did not verify against any of the {} trusted key(s)",
        trusted_keys.len()
    ))
}

/// Extract the tool binary from the (already signature-verified) tarball, in
/// memory. Accepts the fork names (`envk` / `envk-source`) and the upstream
/// names a re-hosted mirror tarball still carries (`envkey` /
/// `envkey-source`), + `.exe`.
fn extract_binary_from_tarball(tool: Tool, tarball: &[u8]) -> Result<Vec<u8>, String> {
    use std::io::Read;
    let gz = flate2::read::GzDecoder::new(tarball);
    let mut archive = tar::Archive::new(gz);
    let wanted: &[&str] = match tool {
        Tool::Cli => &["envk", "envk.exe", "envkey", "envkey.exe"],
        Tool::EnvkeySource => &[
            "envk-source",
            "envk-source.exe",
            "envkey-source",
            "envkey-source.exe",
        ],
    };
    for entry in archive
        .entries()
        .map_err(|e| format!("cannot read tarball: {e}"))?
    {
        let mut entry = entry.map_err(|e| format!("cannot read tarball: {e}"))?;
        let name = entry
            .path()
            .map_err(|e| format!("bad tarball entry: {e}"))?
            .file_name()
            .unwrap_or_default()
            .to_owned();
        if wanted.iter().any(|w| OsStr::new(w) == name) && entry.header().entry_type().is_file() {
            let mut binary = Vec::new();
            entry
                .read_to_end(&mut binary)
                .map_err(|e| format!("cannot extract {}: {e}", name.to_string_lossy()))?;
            return Ok(binary);
        }
    }
    Err(format!("no {} found in tarball", wanted[0]))
}

/// Write verified bytes to the final path via the shared temp+rename
/// discipline (see `install_from_temp`).
fn install_bytes(bytes: &[u8], target: &Path) -> Result<(), String> {
    install_from_temp(target, |tmp| {
        std::fs::write(tmp, bytes).map_err(|e| format!("write {}: {e}", tmp.display()))
    })
}

/// Production fetch: `Some(bytes)` on success, `None` on 404 (the caller
/// fails closed), `Err` on any transport error or other non-2xx. Sync —
/// 5.4 runs it on a background thread.
fn http_fetch(url: &str) -> Result<Option<Vec<u8>>, String> {
    let response = reqwest::blocking::get(url).map_err(|e| format!("GET {url}: {e}"))?;
    if response.status() == reqwest::StatusCode::NOT_FOUND {
        return Ok(None);
    }
    if !response.status().is_success() {
        return Err(format!("GET {url}: HTTP {}", response.status()));
    }
    response
        .bytes()
        .map(|b| Some(b.to_vec()))
        .map_err(|e| format!("GET {url}: reading body: {e}"))
}

/// Download a signed artifact and install it — the shape 5.4's update path
/// and 5.5's fork-key work plug into. The security property is the ORDERING
/// (two-phase, mirroring fetch_sidecars.sh): asset + .minisig land in
/// memory, the signature verifies against `trusted_keys`, and ONLY then is
/// the binary extracted and written to the final path. Every failure mode —
/// missing asset, missing .minisig, unparseable key or signature, wrong
/// key, tampered bytes, binary absent from the tarball — returns Err with
/// the final path never created and the temp file removed (nothing written
/// outside temp).
///
/// `fetch` is the injectable seam (tests stub it; production wires
/// `http_fetch` through `download_and_install`).
pub fn download_verify_install(
    tool: Tool,
    version: &str,
    bin_dir: &Path,
    path_var: Option<&OsStr>,
    trusted_keys: &[impl AsRef<str>],
    fetch: impl Fn(&str) -> Result<Option<Vec<u8>>, String>,
) -> Result<PathBuf, String> {
    let (asset_url, sig_url) = artifact_urls(tool, version)
        .ok_or_else(|| format!("no artifact for target triple {:?}", target_triple()))?;
    let asset = fetch(&asset_url)?.ok_or_else(|| format!("artifact not found: {asset_url}"))?;
    // fail closed: no signature file, no install
    let minisig = fetch(&sig_url)?.ok_or_else(|| format!("signature not found: {sig_url}"))?;
    verify_artifact(&asset, &String::from_utf8_lossy(&minisig), trusted_keys)?;
    let binary = extract_binary_from_tarball(tool, &asset)?;
    let target = bin_dir.join(install_name(tool));
    install_bytes(&binary, &target)?;
    install_alias(bin_dir, &alias_name(tool), &install_name(tool), path_var);
    if tool == Tool::EnvkeySource {
        install_alias(bin_dir, "es", "envk-source", path_var);
    }
    println!(
        "[envk] installed {tool:?} {version} (minisign-verified) -> {}",
        target.display()
    );
    Ok(target)
}

/// Production entry point: real HTTP against the configured base URL and
/// the embedded trusted key list.
pub fn download_and_install(tool: Tool, version: &str, bin_dir: &Path) -> Result<PathBuf, String> {
    download_verify_install(
        tool,
        version,
        bin_dir,
        std::env::var_os("PATH").as_deref(),
        &trusted_keys_for(tool, version),
        http_fetch,
    )
}

#[cfg(test)]
mod tests {
    use super::*;

    /// Drive `check_status` against a fake filesystem: `fs` maps a path to
    /// its `--version` result (Ok = trimmed output, Err = exec failure).
    /// Paths absent from `fs` do not exist.
    fn check(candidates: &[&str], bundled: &str, fs: &[(&str, Result<&str, &str>)]) -> Status {
        let candidates: Vec<PathBuf> = candidates.iter().map(PathBuf::from).collect();
        check_status(
            &candidates,
            bundled,
            |path| fs.iter().any(|(p, _)| Path::new(p) == path),
            |path| match fs.iter().find(|(p, _)| Path::new(p) == path) {
                Some((_, Ok(version))) => Ok(version.to_string()),
                Some((_, Err(err))) => Err(err.to_string()),
                None => panic!("read_version called for non-existent {}", path.display()),
            },
        )
    }

    const CLI_CANDIDATES: &[&str] = &["/usr/local/bin/envk"];
    const SOURCE_CANDIDATES: &[&str] = &["/usr/local/bin/envk-source"];

    #[test]
    fn bundled_versions_match_sidecar_pins() {
        // Single source of truth: releases/*-version.txt == fetch_sidecars.sh
        // pins (CLI 2.5.0, envkey-source 2.4.3).
        assert_eq!(bundled_version(Tool::Cli), "2.5.0");
        assert_eq!(bundled_version(Tool::EnvkeySource), "2.4.3");
    }

    #[test]
    fn startup_trigger_installs_only_missing_or_outdated() {
        // 5.4 policy: Unknown is logged + skipped, never treated as Missing;
        // Current (incl. newer-installed) never touches the filesystem.
        assert!(should_install(&Status::Missing));
        assert!(should_install(&Status::Outdated {
            installed: "1.0.0".into(),
            bundled: "2.0.0".into()
        }));
        assert!(!should_install(&Status::Current));
        assert!(!should_install(&Status::Unknown {
            reason: "boom".into()
        }));
    }

    #[test]
    fn candidate_paths_match_ts_get_bin_path() {
        if cfg!(windows) {
            return; // win32 dirs depend on USERPROFILE; logic is the same shape
        }
        let home = PathBuf::from(std::env::var_os("HOME").expect("HOME set for tests"));
        // system dir first (existing installs win), then the user bin install
        // target (~/.local/bin, matching the shell installers), then legacy
        // ~/bin from older desktop builds/installers. The fork names only:
        // a legacy envkey-source install reads Missing and heals via the
        // new name instead of shadowing the fresh install forever.
        assert_eq!(
            candidate_paths(Tool::Cli),
            [
                PathBuf::from("/usr/local/bin/envk"),
                home.join(".local/bin/envk"),
                home.join("bin/envk"),
            ]
        );
        assert_eq!(
            candidate_paths(Tool::EnvkeySource),
            [
                PathBuf::from("/usr/local/bin/envk-source"),
                home.join(".local/bin/envk-source"),
                home.join("bin/envk-source"),
            ]
        );
    }

    #[test]
    fn cli_missing_when_no_candidate_exists() {
        assert_eq!(check(CLI_CANDIDATES, "2.5.0", &[]), Status::Missing);
    }

    #[test]
    fn cli_outdated_reports_installed_and_bundled() {
        let fs = [("/usr/local/bin/envk", Ok("2.4.9"))];
        assert_eq!(
            check(CLI_CANDIDATES, "2.5.0", &fs),
            Status::Outdated {
                installed: "2.4.9".into(),
                bundled: "2.5.0".into()
            }
        );
    }

    #[test]
    fn cli_current_when_equal() {
        let fs = [("/usr/local/bin/envk", Ok("2.5.0"))];
        assert_eq!(check(CLI_CANDIDATES, "2.5.0", &fs), Status::Current);
    }

    #[test]
    fn cli_newer_than_bundled_is_current_not_downgraded() {
        // Divergence from TS string equality (would reinstall bundled);
        // mirrors core_proc.rs "newer running version: adopt".
        let fs = [("/usr/local/bin/envk", Ok("3.0.0"))];
        assert_eq!(check(CLI_CANDIDATES, "2.5.0", &fs), Status::Current);
    }

    #[test]
    fn cli_unparseable_version_is_unknown() {
        let fs = [("/usr/local/bin/envk", Ok("envkey v2.5.0 (build abc)"))];
        assert!(matches!(
            check(CLI_CANDIDATES, "2.5.0", &fs),
            Status::Unknown { .. }
        ));
        // empty output (TS `res?.trim() || false`)
        let fs = [("/usr/local/bin/envk", Ok(""))];
        assert!(matches!(
            check(CLI_CANDIDATES, "2.5.0", &fs),
            Status::Unknown { .. }
        ));
    }

    #[test]
    fn cli_version_command_failure_is_unknown() {
        let fs = [("/usr/local/bin/envk", Err("Permission denied"))];
        assert!(matches!(
            check(CLI_CANDIDATES, "2.5.0", &fs),
            Status::Unknown { .. }
        ));
    }

    #[test]
    fn envkey_source_missing_when_neither_candidate_exists() {
        assert_eq!(check(SOURCE_CANDIDATES, "2.4.3", &[]), Status::Missing);
    }

    #[test]
    fn legacy_envkey_source_is_not_a_candidate_and_heals() {
        // The fork checks only the new names: a legacy envkey-source install
        // (any version) reads Missing, one install of envk-source fixes it,
        // and the old file is left alone (the alias step skips a taken name).
        let fs = [("/usr/local/bin/envkey-source", Ok("2.4.2"))];
        assert_eq!(check(SOURCE_CANDIDATES, "2.4.3", &fs), Status::Missing);
    }

    #[test]
    fn envk_source_outdated_reports_installed_and_bundled() {
        let fs = [("/usr/local/bin/envk-source", Ok("2.4.2"))];
        assert_eq!(
            check(SOURCE_CANDIDATES, "2.4.3", &fs),
            Status::Outdated {
                installed: "2.4.2".into(),
                bundled: "2.4.3".into()
            }
        );
    }

    #[test]
    fn envk_source_unparseable_is_unknown() {
        let fs = [("/usr/local/bin/envk-source", Ok("not a version"))];
        assert!(matches!(
            check(SOURCE_CANDIDATES, "2.4.3", &fs),
            Status::Unknown { .. }
        ));
    }

    /// Real-host smoke (brief verification): the actual check against this
    /// machine's /usr/local/bin (envkey 2.5.0, envkey-source 2.4.3).
    /// Run with `cargo test -- --ignored`.
    #[test]
    #[ignore]
    fn host_smoke_current_verdicts() {
        let cli = check_tool(Tool::Cli);
        let source = check_tool(Tool::EnvkeySource);
        println!("envk: {cli:?} (bundled {})", bundled_version(Tool::Cli));
        println!(
            "envk-source: {source:?} (bundled {})",
            bundled_version(Tool::EnvkeySource)
        );
        assert_eq!(cli, Status::Current);
        assert_eq!(source, Status::Current);
    }

    // ---- install (5.2) ----

    /// Unique scratch dir under /tmp/opencode (host preference). Removed
    /// first so reruns are clean. Never the real HOME.
    fn temp_dir(tag: &str) -> PathBuf {
        use std::sync::atomic::{AtomicUsize, Ordering};
        static SEQ: AtomicUsize = AtomicUsize::new(0);
        let dir = PathBuf::from("/tmp/opencode").join(format!(
            "envk-52-{}-{}-{}",
            tag,
            std::process::id(),
            SEQ.fetch_add(1, Ordering::Relaxed)
        ));
        let _ = std::fs::remove_dir_all(&dir);
        std::fs::create_dir_all(&dir).unwrap();
        dir
    }

    #[cfg(unix)]
    fn chmod_exec(path: &Path) {
        use std::os::unix::fs::PermissionsExt;
        std::fs::set_permissions(path, std::fs::Permissions::from_mode(0o755)).unwrap();
    }

    #[test]
    fn install_targets_match_spec() {
        if cfg!(windows) {
            return; // win32 dir depends on USERPROFILE; shape is the same
        }
        // ~/.local/bin on all platforms, matching the shell installers and
        // the CLI self-upgrade realignment (no sudo dependency)
        let home = PathBuf::from(std::env::var_os("HOME").expect("HOME set for tests"));
        assert_eq!(install_bin_dir(), home.join(".local/bin"));
        assert_eq!(install_name(Tool::Cli), "envk");
        assert_eq!(install_name(Tool::EnvkeySource), "envk-source");
        assert_eq!(alias_name(Tool::Cli), "envkey");
        assert_eq!(alias_name(Tool::EnvkeySource), "envkey-source");
    }

    #[cfg(unix)]
    #[test]
    fn legacy_bin_copies_removed_after_install_into_local_bin() {
        let legacy = temp_dir("legacy-clean");
        let current = temp_dir("legacy-clean-current");
        // Legacy ~/bin: real binaries + aliases created by older builds.
        std::fs::write(legacy.join("envk"), "old envk").unwrap();
        std::os::unix::fs::symlink(legacy.join("envk"), legacy.join("envkey")).unwrap();
        std::fs::write(legacy.join("envk-source"), "old source").unwrap();
        std::os::unix::fs::symlink(legacy.join("envk-source"), legacy.join("envkey-source")).unwrap();
        std::os::unix::fs::symlink(legacy.join("envk-source"), legacy.join("es")).unwrap();
        // Replacements in the new dir.
        std::fs::write(current.join("envk"), "new envk").unwrap();
        std::fs::write(current.join("envk-source"), "new source").unwrap();

        let removed = cleanup_legacy_tool_in(&legacy, &current, Tool::Cli);
        assert_eq!(
            removed,
            [legacy.join("envk"), legacy.join("envkey")]
        );
        assert!(!legacy.join("envk").exists());
        assert!(!legacy.join("envkey").exists());
        // envk-source's files are untouched by the CLI cleanup.
        assert!(legacy.join("envk-source").exists());

        let removed = cleanup_legacy_tool_in(&legacy, &current, Tool::EnvkeySource);
        assert_eq!(
            removed,
            [
                legacy.join("envk-source"),
                legacy.join("envkey-source"),
                legacy.join("es")
            ]
        );
    }

    #[cfg(unix)]
    #[test]
    fn legacy_cleanup_skips_foreign_alias_symlink() {
        let legacy = temp_dir("legacy-alien");
        let current = temp_dir("legacy-alien-current");
        std::fs::write(legacy.join("envk"), "old").unwrap();
        std::os::unix::fs::symlink("/bin/true", legacy.join("envkey")).unwrap();
        std::fs::write(current.join("envk"), "new").unwrap();
        std::fs::write(current.join("envkey"), "new alias").unwrap();
        let removed = cleanup_legacy_tool_in(&legacy, &current, Tool::Cli);
        assert_eq!(removed, [legacy.join("envk")]);
        assert!(legacy.join("envkey").exists(), "foreign symlink left alone");
    }

    #[cfg(unix)]
    #[test]
    fn legacy_cleanup_keeps_files_without_a_replacement() {
        let legacy = temp_dir("legacy-keep");
        let current = temp_dir("legacy-keep-current");
        std::fs::write(legacy.join("envk"), "only copy").unwrap();
        std::os::unix::fs::symlink(legacy.join("envk"), legacy.join("envkey")).unwrap();
        // No envk in current dir: nothing may be deleted from the only copy.
        assert!(cleanup_legacy_tool_in(&legacy, &current, Tool::Cli).is_empty());
        assert!(legacy.join("envk").exists());
        assert!(legacy.join("envkey").exists());
        // Same dir on both sides: no-op.
        assert!(cleanup_legacy_tool_in(&legacy, &legacy, Tool::Cli).is_empty());
        assert!(legacy.join("envk").exists());
    }

    #[test]
    fn sidecar_paths_resolve_in_dev_tree() {
        // cargo test runs from target/debug/deps, so this exercises the
        // src-tauri/binaries/ fallback; tauri dev / packaged hit the
        // exe-adjacent branch instead.
        for tool in [Tool::Cli, Tool::EnvkeySource] {
            let path = sidecar_path(tool).expect("sidecar present in dev tree");
            assert!(path.exists());
            assert!(path
                .file_name()
                .unwrap()
                .to_string_lossy()
                .starts_with(sidecar_stem(tool)));
        }
    }

    #[test]
    fn install_never_touches_current_or_unknown() {
        // binding rule: install ONLY on Missing | Outdated — a Current
        // verdict (incl. a newer install) and Unknown must not touch the FS
        let dir = temp_dir("decision");
        let sentinel = dir.join("envk");
        std::fs::write(&sentinel, "user-installed-newer-binary").unwrap();
        assert_eq!(install_tool(Tool::Cli, &Status::Current, &dir).unwrap(), None);
        assert_eq!(
            install_tool(Tool::Cli, &Status::Unknown { reason: "x".into() }, &dir).unwrap(),
            None
        );
        assert_eq!(
            std::fs::read(&sentinel).unwrap(),
            b"user-installed-newer-binary",
            "never downgrade / overwrite a current or unknown install"
        );
    }

    #[test]
    fn install_missing_copies_sidecar_atomically() {
        let dir = temp_dir("missing");
        let installed = install_tool_scanned(
            Tool::Cli,
            &Status::Missing,
            &dir,
            Some(std::ffi::OsStr::new("")),
        )
        .unwrap()
        .unwrap();
        assert_eq!(installed, dir.join("envk"));
        let source = sidecar_path(Tool::Cli).unwrap();
        assert_eq!(
            std::fs::read(&installed).unwrap().len(),
            std::fs::read(&source).unwrap().len()
        );
        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            assert_eq!(
                std::fs::metadata(&installed).unwrap().permissions().mode() & 0o777,
                0o755
            );
        }
        // the compat alias lands beside it; atomicity: no temp leftovers
        let mut names: Vec<_> = std::fs::read_dir(&dir)
            .unwrap()
            .map(|e| e.unwrap().file_name())
            .collect();
        names.sort();
        assert_eq!(
            names,
            [
                std::ffi::OsString::from("envk"),
                std::ffi::OsString::from("envkey")
            ]
        );
    }

    /// No Missing→install→Missing loop when 5.4 wires check+install: the
    /// install target is in the check's candidate list, and a fresh install
    /// into a user bin dir reads back as `Current` (real sidecar copy, real
    /// `--version` exec).
    #[cfg(unix)] // windows cannot exec the copied binary on this host
    #[test]
    fn user_bin_install_is_found_by_check() {
        assert!(candidate_paths(Tool::Cli).contains(&install_bin_dir().join("envk")));
        let dir = temp_dir("loop");
        install_tool(Tool::Cli, &Status::Missing, &dir)
            .unwrap()
            .unwrap();
        assert_eq!(
            check_status(
                &[dir.join("envk")],
                bundled_version(Tool::Cli),
                |p| p.exists(),
                run_version,
            ),
            Status::Current
        );
    }

    #[test]
    fn install_outdated_overwrites_existing_binary() {
        let dir = temp_dir("outdated");
        let target = dir.join("envk");
        std::fs::write(&target, "old 2.4.9 bytes").unwrap();
        let installed = install_tool(
            Tool::Cli,
            &Status::Outdated {
                installed: "2.4.9".into(),
                bundled: bundled_version(Tool::Cli).into(),
            },
            &dir,
        )
        .unwrap()
        .unwrap();
        assert_eq!(installed, target);
        assert_eq!(
            std::fs::read(&target).unwrap().len(),
            std::fs::read(sidecar_path(Tool::Cli).unwrap()).unwrap().len()
        );
    }

    #[cfg(unix)] // the fake legacy install is a sh script; windows cannot exec it
    #[test]
    fn legacy_envkey_source_never_overwritten_by_alias() {
        let dir = temp_dir("legacy");
        let legacy = dir.join("envkey-source");
        std::fs::write(&legacy, "#!/bin/sh\necho 1.9.0\n").unwrap();
        chmod_exec(&legacy);
        // install lands the new name; the alias step sees the taken path
        // and leaves the legacy binary alone
        let installed = install_tool_scanned(
            Tool::EnvkeySource,
            &Status::Missing,
            &dir,
            Some(std::ffi::OsStr::new("")),
        )
        .unwrap()
        .unwrap();
        assert_eq!(installed, dir.join("envk-source"));
        assert_eq!(
            std::fs::read(&legacy).unwrap(),
            b"#!/bin/sh\necho 1.9.0\n",
            "a real file at the alias path is never overwritten"
        );
    }

    /// Production candidate shape for envk-source with fake dirs — the
    /// loop-class scenario tests stay hermetic (no real host dir is read
    /// or execed; fake binaries are sh scripts, installs copy the real
    /// sidecar).
    #[cfg(unix)]
    fn source_candidates(sys: &Path, user: &Path) -> Vec<PathBuf> {
        vec![sys.join("envk-source"), user.join("envk-source")]
    }

    #[cfg(unix)]
    fn fake_bin(dir: &Path, name: &str, version: &str) -> PathBuf {
        let path = dir.join(name);
        std::fs::write(&path, format!("#!/bin/sh\necho {version}\n")).unwrap();
        chmod_exec(&path);
        path
    }

    /// Loop-class scenario 1: legacy v1 `envkey-source` at the fake system
    /// dir, nothing under the new name — check `Missing` (legacy names are
    /// not candidates), one install lands `envk-source` in the user bin,
    /// re-check = `Current`, the v1 is untouched.
    #[cfg(unix)]
    #[test]
    fn legacy_v1_heals_to_new_name_and_closes_check_loop() {
        let sys = temp_dir("loop1-sys");
        let user = temp_dir("loop1-user");
        let v1 = fake_bin(&sys, "envkey-source", "1.9.0");
        let check = || {
            check_status(
                &source_candidates(&sys, &user),
                bundled_version(Tool::EnvkeySource),
                |p| p.exists(),
                run_version,
            )
        };
        assert_eq!(check(), Status::Missing);
        let installed = install_tool_scanned(
            Tool::EnvkeySource,
            &Status::Missing,
            &user,
            Some(std::ffi::OsStr::new("")),
        )
        .unwrap()
        .unwrap();
        assert_eq!(installed, user.join("envk-source"));
        assert_eq!(check(), Status::Current);
        // the v1 is never overwritten
        assert_eq!(std::fs::read(&v1).unwrap(), b"#!/bin/sh\necho 1.9.0\n");
    }

    /// Loop-class scenario 3 (ruling-induced): outdated plain `envk` at
    /// the fake system dir, nothing in the user bin — install goes to the
    /// user bin, re-check = `Current` (newest wins across dirs).
    #[cfg(unix)]
    #[test]
    fn outdated_system_cli_installs_user_bin_and_closes_loop() {
        let sys = temp_dir("loop3-sys");
        let user = temp_dir("loop3-user");
        fake_bin(&sys, "envk", "2.4.9");
        let check = || {
            check_status(
                &[sys.join("envk"), user.join("envk")],
                bundled_version(Tool::Cli),
                |p| p.exists(),
                run_version,
            )
        };
        assert!(matches!(check(), Status::Outdated { .. }));
        let installed = install_tool_scanned(
            Tool::Cli,
            &Status::Outdated {
                installed: "2.4.9".into(),
                bundled: bundled_version(Tool::Cli).into(),
            },
            &user,
            Some(std::ffi::OsStr::new("")),
        )
        .unwrap()
        .unwrap();
        assert_eq!(installed, user.join("envk"));
        assert_eq!(check(), Status::Current);
    }

    /// Regression scenario 4: no candidates -> `Missing` -> install ->
    /// `Current`.
    #[cfg(unix)]
    #[test]
    fn missing_then_install_then_current() {
        let sys = temp_dir("loop4-sys");
        let user = temp_dir("loop4-user");
        let check = || {
            check_status(
                &[sys.join("envk"), user.join("envk")],
                bundled_version(Tool::Cli),
                |p| p.exists(),
                run_version,
            )
        };
        assert_eq!(check(), Status::Missing);
        install_tool_scanned(
            Tool::Cli,
            &Status::Missing,
            &user,
            Some(std::ffi::OsStr::new("")),
        )
        .unwrap()
        .unwrap();
        assert_eq!(check(), Status::Current);
    }

    /// Regression scenario 5: newest candidate == bundled -> `Current`,
    /// install does nothing (the host-smoke case: `/usr/local/bin` 2.5.0).
    #[cfg(unix)]
    #[test]
    fn current_candidate_reports_current_and_skips_install() {
        let sys = temp_dir("loop5-sys");
        let user = temp_dir("loop5-user");
        let bundled = bundled_version(Tool::Cli);
        fake_bin(&sys, "envk", bundled);
        let check = || {
            check_status(
                &[sys.join("envk"), user.join("envk")],
                bundled,
                |p| p.exists(),
                run_version,
            )
        };
        assert_eq!(check(), Status::Current);
        assert_eq!(
            install_tool_scanned(
                Tool::Cli,
                &Status::Current,
                &user,
                Some(std::ffi::OsStr::new(""))
            )
            .unwrap(),
            None
        );
        // nothing written
        assert_eq!(std::fs::read_dir(&user).unwrap().count(), 0);
    }

    #[test]
    fn unreadable_candidates_are_skipped_not_fatal() {
        // ruling: a broken sibling must not sink the check
        let fs = [
            ("/usr/local/bin/envk", Err("Permission denied")),
            ("/home/u/bin/envk", Ok("2.5.0")),
        ];
        assert_eq!(
            check(&["/usr/local/bin/envk", "/home/u/bin/envk"], "2.5.0", &fs),
            Status::Current
        );
        // all existing candidates unreadable (exec error or garbage) -> Unknown
        let fs = [
            ("/usr/local/bin/envk", Err("boom")),
            ("/home/u/bin/envk", Ok("garbage output")),
        ];
        assert!(matches!(
            check(&["/usr/local/bin/envk", "/home/u/bin/envk"], "2.5.0", &fs),
            Status::Unknown { .. }
        ));
    }

    #[cfg(unix)]
    #[test]
    fn es_alias_created_unless_already_on_path() {
        let dir = temp_dir("es");
        let source_bin = dir.join("envk-source");
        std::fs::write(&source_bin, "#!/bin/sh\necho 2.4.3\n").unwrap();
        chmod_exec(&source_bin);
        let fake_path = temp_dir("es-path");
        // no `es` on the fake PATH -> link created, points at envk-source
        let link = install_alias(&dir, "es", "envk-source", Some(fake_path.as_os_str()))
            .expect("link created");
        assert_eq!(link, dir.join("es"));
        assert_eq!(std::fs::read_link(&link).unwrap(), source_bin);
        // link already exists -> untouched (TS :405-407)
        assert_eq!(
            install_alias(&dir, "es", "envk-source", Some(fake_path.as_os_str())),
            None
        );
        // an `es` already resolves on PATH -> no link (TS which('es') :388-403)
        let dir2 = temp_dir("es2");
        let source2 = dir2.join("envk-source");
        std::fs::write(&source2, "#!/bin/sh\n").unwrap();
        chmod_exec(&source2);
        let path_with_es = temp_dir("es-existing");
        std::fs::write(path_with_es.join("es"), "").unwrap();
        chmod_exec(&path_with_es.join("es"));
        assert_eq!(
            install_alias(&dir2, "es", "envk-source", Some(path_with_es.as_os_str())),
            None
        );
        assert!(std::fs::symlink_metadata(dir2.join("es")).is_err());
        // no envk-source at all -> no dangling link (divergence from TS)
        let dir3 = temp_dir("es3");
        assert_eq!(
            install_alias(&dir3, "es", "envk-source", Some(fake_path.as_os_str())),
            None
        );
    }

    #[test]
    fn path_guidance_only_when_dir_off_path() {
        let dir = temp_dir("guidance");
        let on_path = std::ffi::OsString::from(format!("{}:/other", dir.display()));
        assert!(path_guidance(&dir, Some(&on_path)).is_none());
        let guidance = path_guidance(&dir, Some(std::ffi::OsStr::new("/other"))).unwrap();
        assert!(guidance.contains(&dir.display().to_string()));
        assert!(path_guidance(&dir, None).is_some());
    }

    /// Brief verification: real install from the real sidecars into a temp
    /// HOME bin dir, then both binaries execute via PATH and print the
    /// pinned versions (`PATH=$HOME/bin envkey --version` equivalent).
    /// NEVER runs against the real HOME. Run with `cargo test -- --ignored`.
    #[test]
    #[ignore]
    fn temp_home_install_then_execute_via_path() {
        let home = PathBuf::from("/tmp/opencode/envk-52-home");
        let bin = home.join("bin");
        let _ = std::fs::remove_dir_all(&bin);
        std::fs::create_dir_all(&bin).unwrap();

        for tool in [Tool::Cli, Tool::EnvkeySource] {
            let installed = install_tool(tool, &Status::Missing, &bin)
                .expect("install")
                .expect("Missing always installs");
            println!("installed {}", installed.display());
        }

        for (name, want) in [
            ("envk", bundled_version(Tool::Cli)),
            ("envk-source", bundled_version(Tool::EnvkeySource)),
        ] {
            let output = std::process::Command::new(name)
                .arg("--version")
                .env("HOME", &home)
                .env("PATH", &bin)
                .output()
                .unwrap_or_else(|e| panic!("`{name} --version` via PATH: {e}"));
            let got = String::from_utf8_lossy(&output.stdout).trim().to_string();
            assert_eq!(got, want, "{name} --version");
            println!("PATH={} {name} --version -> {got}", bin.display());
        }

        // the check finds both installs in the user bin dir — closes the
        // loop (no Missing→install→Missing when 5.4 wires check+install)
        let status = check_status(
            &[bin.join("envk")],
            bundled_version(Tool::Cli),
            |p| p.exists(),
            run_version,
        );
        assert_eq!(status, Status::Current);
        let status = check_status(
            &[bin.join("envk-source")],
            bundled_version(Tool::EnvkeySource),
            |p| p.exists(),
            run_version,
        );
        assert_eq!(status, Status::Current);

        println!(
            "path guidance (temp bin dir is off the real PATH): {:?}",
            path_guidance(&bin, std::env::var_os("PATH").as_deref())
        );
    }

    // ---- download + verify (5.3) ----

    /// Throwaway signer for fixtures (dev-dep `minisign`; shipped code only
    /// ever verifies via minisign-verify).
    struct Signer(minisign::KeyPair);

    impl Signer {
        fn generate() -> Signer {
            Signer(minisign::KeyPair::generate_unencrypted_keypair().unwrap())
        }
        /// minisign.pub-style text (comment + base64 key line).
        fn public_key(&self) -> String {
            self.0.pk.to_box().unwrap().to_string()
        }
        /// .minisig-file text for `bytes`.
        fn sign(&self, bytes: &[u8]) -> String {
            minisign::sign(None, &self.0.sk, std::io::Cursor::new(bytes), None, None)
                .unwrap()
                .into_string()
        }
    }

    fn tar_gz(name: &str, content: &[u8]) -> Vec<u8> {
        let mut enc = flate2::write::GzEncoder::new(Vec::new(), flate2::Compression::default());
        {
            let mut builder = tar::Builder::new(&mut enc);
            let mut header = tar::Header::new_gnu();
            header.set_size(content.len() as u64);
            header.set_mode(0o755);
            header.set_cksum();
            builder.append_data(&mut header, name, content).unwrap();
        }
        enc.finish().unwrap()
    }

    /// Base-relative (asset url, minisig url) — used as URL suffixes so the
    /// tests are immune to the base-URL env override racing with them.
    fn release_paths(tool: Tool, version: &str) -> (String, String) {
        artifact_urls_with_base("", tool, version).unwrap()
    }

    /// A signed fake release: (asset tarball, .minisig text, signer).
    fn signed_release(tool: Tool) -> (Vec<u8>, String, Signer) {
        let signer = Signer::generate();
        let (tarball, sig) = signed_release_with(tool, &signer);
        (tarball, sig, signer)
    }

    fn signed_release_with(tool: Tool, signer: &Signer) -> (Vec<u8>, String) {
        let (inner_name, inner_bytes) = match tool {
            Tool::Cli => ("envk", b"fake-new-cli".as_slice()),
            Tool::EnvkeySource => ("envk-source", b"fake-new-source".as_slice()),
        };
        let tarball = tar_gz(inner_name, inner_bytes);
        let sig = signer.sign(&tarball);
        (tarball, sig)
    }

    /// Stub storage: match on URL suffix (see `release_paths`); absent ->
    /// Ok(None) (404).
    fn stub_storage(files: Vec<(String, Vec<u8>)>) -> impl Fn(&str) -> Result<Option<Vec<u8>>, String> {
        move |url| Ok(files.iter().find(|(path, _)| url.ends_with(path.as_str())).map(|(_, b)| b.clone()))
    }

    /// Run a download against `files` (keyed by URL suffix) and assert the
    /// rejection is total: Err (mentioning `why`), the final install path
    /// never created, and the bin dir left completely empty (no temp
    /// leftovers either).
    fn assert_rejected(
        tool: Tool,
        files: Vec<(String, Vec<u8>)>,
        trusted: &[impl AsRef<str>],
        why: &str,
    ) {
        let dir = temp_dir("dl-reject");
        let result = download_verify_install(
            tool,
            "9.9.9",
            &dir,
            Some(std::ffi::OsStr::new("")),
            trusted,
            stub_storage(files),
        );
        let err = match result {
            Err(err) => err,
            Ok(target) => panic!("must fail closed ({why}), installed {target:?}"),
        };
        assert!(err.contains(why), "rejection reason {err:?} lacks {why:?}");
        let target = dir.join(install_name(tool));
        assert!(!target.exists(), "rejected artifact must not create the final path");
        assert_eq!(
            std::fs::read_dir(&dir).unwrap().count(),
            0,
            "nothing written outside temp (error: {err})"
        );
    }

    #[test]
    fn artifact_urls_mirror_sidecar_layout() {
        // fork asset layout: <project>/release_artifacts/<version>/<stem>_...
        let go = go_platform().expect("host triple supported");
        let (asset, sig) =
            artifact_urls_with_base("http://127.0.0.1:8000/", Tool::Cli, "2.5.0").unwrap();
        assert_eq!(
            asset,
            format!("http://127.0.0.1:8000/cli/release_artifacts/2.5.0/envk_2.5.0_{go}.tar.gz")
        );
        assert_eq!(sig, format!("{asset}.minisig"));
        let (asset, _) =
            artifact_urls_with_base("http://h/", Tool::EnvkeySource, "2.4.3").unwrap();
        assert!(asset
            .starts_with("http://h/source/release_artifacts/2.4.3/envk-source_2.4.3_"));
    }

    #[test]
    fn base_url_env_override() {
        std::env::set_var(RELEASES_BASE_URL_ENV, "http://127.0.0.1:9"); // no trailing slash
        let (asset, _) = artifact_urls(Tool::Cli, "1.0.0").unwrap();
        std::env::remove_var(RELEASES_BASE_URL_ENV);
        assert!(asset.starts_with("http://127.0.0.1:9/cli/release_artifacts/1.0.0/"));
    }

    #[test]
    fn embedded_trusted_keys_are_parseable() {
        // fail-closed sanity: if a shipped key did not parse, every
        // download would die in verify_artifact
        for key in [FORK_PUBLIC_KEY, UPSTREAM_PUBLIC_KEY] {
            let line = key.lines().rev().map(str::trim).find(|l| !l.is_empty()).unwrap();
            minisign_verify::PublicKey::from_base64(line).expect("embedded key parses");
        }
    }

    #[test]
    fn good_signature_installs_verified_binary() {
        let dir = temp_dir("dl-good");
        let (tarball, sig, signer) = signed_release(Tool::Cli);
        let (asset_path, sig_path) = release_paths(Tool::Cli, "9.9.9");
        let target = download_verify_install(
            Tool::Cli,
            "9.9.9",
            &dir,
            Some(std::ffi::OsStr::new("")),
            &[signer.public_key()],
            stub_storage(vec![
                (asset_path, tarball),
                (sig_path, sig.into_bytes()),
            ]),
        )
        .unwrap();
        assert_eq!(target, dir.join("envk"));
        assert_eq!(std::fs::read(&target).unwrap(), b"fake-new-cli");
        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            assert_eq!(
                std::fs::metadata(&target).unwrap().permissions().mode() & 0o777,
                0o755
            );
        }
        // the binary + its compat alias — no temp leftovers
        let mut names: Vec<_> = std::fs::read_dir(&dir)
            .unwrap()
            .map(|e| e.unwrap().file_name())
            .collect();
        names.sort();
        assert_eq!(
            names,
            [
                std::ffi::OsString::from("envk"),
                std::ffi::OsString::from("envkey")
            ]
        );
    }

    #[test]
    fn tampered_artifact_rejected_nothing_written() {
        let (mut tarball, sig, signer) = signed_release(Tool::Cli);
        let last = tarball.len() - 1;
        tarball[last] ^= 0xFF; // tamper AFTER signing
        let (asset_path, sig_path) = release_paths(Tool::Cli, "9.9.9");
        assert_rejected(
            Tool::Cli,
            vec![(asset_path, tarball), (sig_path, sig.into_bytes())],
            &[signer.public_key()],
            "did not verify", // rejected on signature, not on incidental gzip damage
        );
    }

    #[test]
    fn wrong_key_signature_rejected_nothing_written() {
        let (tarball, sig, _attacker) = signed_release(Tool::Cli);
        let trusted_key = Signer::generate().public_key(); // honest but different key
        let (asset_path, sig_path) = release_paths(Tool::Cli, "9.9.9");
        assert_rejected(
            Tool::Cli,
            vec![(asset_path, tarball), (sig_path, sig.into_bytes())],
            &[trusted_key],
            "did not verify",
        );
    }

    #[test]
    fn missing_signature_rejected_nothing_written() {
        let (tarball, _sig, signer) = signed_release(Tool::Cli);
        let (asset_path, _sig_path) = release_paths(Tool::Cli, "9.9.9");
        // asset present, .minisig absent (404) -> fail closed
        assert_rejected(
            Tool::Cli,
            vec![(asset_path, tarball)],
            &[signer.public_key()],
            "signature not found",
        );
    }

    #[test]
    fn unparseable_trusted_key_fails_closed() {
        let (tarball, sig, signer) = signed_release(Tool::Cli);
        let (asset_path, sig_path) = release_paths(Tool::Cli, "9.9.9");
        // even a valid signature must not install when a trusted key cannot
        // be parsed (the list is trusted, not best-effort)
        assert_rejected(
            Tool::Cli,
            vec![(asset_path, tarball), (sig_path, sig.into_bytes())],
            &["not a minisign key".to_string(), signer.public_key()],
            "unparseable trusted key",
        );
    }

    #[test]
    fn verify_artifact_accepts_any_key_in_trusted_list() {
        // the 5.5 shape: the fork key joins the list and its signatures pass
        // alongside the upstream key's
        let bytes = b"artifact bytes";
        let upstream = Signer::generate();
        let fork = Signer::generate();
        let fork_sig = fork.sign(bytes);
        assert!(verify_artifact(bytes, &fork_sig, &[upstream.public_key().as_str()]).is_err());
        assert!(verify_artifact(
            bytes,
            &fork_sig,
            &[upstream.public_key().as_str(), fork.public_key().as_str()]
        )
        .is_ok());
    }

    // ---- version-aware trust (5.5) ----

    #[test]
    fn trust_policy_pinned_adds_upstream_otherwise_fork_only() {
        assert_eq!(
            trusted_keys_for_version("2.5.0", "2.5.0", "FORK", "UPSTREAM"),
            ["FORK", "UPSTREAM"]
        );
        assert_eq!(
            trusted_keys_for_version("2.5.1", "2.5.0", "FORK", "UPSTREAM"),
            ["FORK"]
        );
    }

    #[test]
    fn production_trust_policy_uses_pinned_bundled_versions() {
        // pinned (== bundled) -> [fork, upstream]; anything else -> [fork]
        for tool in [Tool::Cli, Tool::EnvkeySource] {
            assert_eq!(
                trusted_keys_for(tool, bundled_version(tool)),
                [FORK_PUBLIC_KEY, UPSTREAM_PUBLIC_KEY]
            );
            assert_eq!(trusted_keys_for(tool, "9.9.9"), [FORK_PUBLIC_KEY]);
        }
    }

    /// The three required cases run end-to-end through
    /// `download_verify_install` with the policy list and throwaway
    /// stand-in keys (the real fork secret is never used in tests).

    #[test]
    fn fork_signed_artifact_installs_at_non_pinned_version() {
        let fork = Signer::generate();
        let upstream = Signer::generate(); // throwaway upstream stand-in
        let (tarball, sig) = signed_release_with(Tool::Cli, &fork);
        let fork_pk = fork.public_key();
        let upstream_pk = upstream.public_key();
        let keys = trusted_keys_for_version("9.9.9", "2.5.0", &fork_pk, &upstream_pk);
        assert_eq!(keys.len(), 1, "non-pinned version is fork-expected");
        let (asset_path, sig_path) = release_paths(Tool::Cli, "9.9.9");
        let dir = temp_dir("trust-fork");
        let target = download_verify_install(
            Tool::Cli,
            "9.9.9",
            &dir,
            Some(std::ffi::OsStr::new("")),
            &keys,
            stub_storage(vec![(asset_path, tarball), (sig_path, sig.into_bytes())]),
        )
        .unwrap();
        assert_eq!(std::fs::read(&target).unwrap(), b"fake-new-cli");
    }

    #[test]
    fn unsigned_artifact_rejected_by_trust_policy() {
        let fork = Signer::generate();
        let upstream = Signer::generate();
        let fork_pk = fork.public_key();
        let upstream_pk = upstream.public_key();
        let keys = trusted_keys_for_version("9.9.9", "2.5.0", &fork_pk, &upstream_pk);
        let (tarball, _sig, _signer) = signed_release(Tool::Cli);
        let (asset_path, _sig_path) = release_paths(Tool::Cli, "9.9.9");
        // asset present, .minisig absent (404) -> fail closed, nothing written
        assert_rejected(Tool::Cli, vec![(asset_path, tarball)], &keys, "signature not found");
    }

    #[test]
    fn upstream_signed_rejected_when_version_not_pinned() {
        let fork = Signer::generate();
        let upstream = Signer::generate();
        let (tarball, sig) = signed_release_with(Tool::Cli, &upstream);
        let fork_pk = fork.public_key();
        let upstream_pk = upstream.public_key();
        let keys = trusted_keys_for_version("9.9.9", "2.5.0", &fork_pk, &upstream_pk);
        let (asset_path, sig_path) = release_paths(Tool::Cli, "9.9.9");
        assert_rejected(
            Tool::Cli,
            vec![(asset_path, tarball), (sig_path, sig.into_bytes())],
            &keys,
            "did not verify",
        );
    }

    #[test]
    fn upstream_signed_installs_at_pinned_version() {
        // the fallback half of the policy: upstream key still works for the
        // pinned artifacts the fork mirrors
        let fork = Signer::generate();
        let upstream = Signer::generate();
        let (tarball, sig) = signed_release_with(Tool::Cli, &upstream);
        let fork_pk = fork.public_key();
        let upstream_pk = upstream.public_key();
        let keys = trusted_keys_for_version("2.5.0", "2.5.0", &fork_pk, &upstream_pk);
        let (asset_path, sig_path) = release_paths(Tool::Cli, "2.5.0");
        let dir = temp_dir("trust-pinned");
        let target = download_verify_install(
            Tool::Cli,
            "2.5.0",
            &dir,
            Some(std::ffi::OsStr::new("")),
            &keys,
            stub_storage(vec![(asset_path, tarball), (sig_path, sig.into_bytes())]),
        )
        .unwrap();
        assert_eq!(std::fs::read(&target).unwrap(), b"fake-new-cli");
    }

    /// Unique scratch dir for sidecar-resolution tests.
    fn scratch_dir(tag: &str) -> PathBuf {
        use std::sync::atomic::{AtomicUsize, Ordering};
        static N: AtomicUsize = AtomicUsize::new(0);
        let dir = std::env::temp_dir().join(format!(
            "envk-cli-install-{}-{}-{tag}",
            std::process::id(),
            N.fetch_add(1, Ordering::Relaxed)
        ));
        let _ = std::fs::remove_dir_all(&dir);
        std::fs::create_dir_all(&dir).unwrap();
        dir
    }

    fn cli_file_name(name: &str) -> String {
        if cfg!(windows) {
            format!("{name}.exe")
        } else {
            name.to_string()
        }
    }

    /// The packaged bundle ships the bare name (Tauri strips the triple);
    /// `tauri dev` / the binaries dir keep the triple name. Both must resolve,
    /// and packaging resolves the bare name first.
    #[test]
    fn sidecar_path_resolves_packaged_bare_and_dev_triple_names() {
        let triple = "x86_64-unknown-linux-gnu";
        let exe_dir = scratch_dir("exe");
        let dev_dir = scratch_dir("dev");

        // Packaged: bare name only beside the exe (the bug being fixed).
        let bare = exe_dir.join(cli_file_name("envk-cli"));
        std::fs::write(&bare, b"bare").unwrap();
        assert_eq!(
            sidecar_path_in(Some(&exe_dir), &dev_dir, Tool::Cli, triple),
            Some(bare.clone())
        );

        // Dev: triple name beside the exe.
        std::fs::remove_file(&bare).unwrap();
        let triple_name = exe_dir.join(cli_file_name(&format!("envk-cli-{triple}")));
        std::fs::write(&triple_name, b"triple").unwrap();
        assert_eq!(
            sidecar_path_in(Some(&exe_dir), &dev_dir, Tool::Cli, triple),
            Some(triple_name.clone())
        );

        // cargo run/test: the binaries staging dir (triple name).
        std::fs::remove_file(&triple_name).unwrap();
        let staged = dev_dir.join(cli_file_name(&format!("envk-cli-{triple}")));
        std::fs::write(&staged, b"staged").unwrap();
        assert_eq!(
            sidecar_path_in(Some(&exe_dir), &dev_dir, Tool::Cli, triple),
            Some(staged)
        );

        // Both present: the packaged bare name wins.
        std::fs::write(&bare, b"bare").unwrap();
        assert_eq!(
            sidecar_path_in(Some(&exe_dir), &dev_dir, Tool::Cli, triple),
            Some(bare)
        );

        let _ = std::fs::remove_dir_all(&exe_dir);
        let _ = std::fs::remove_dir_all(&dev_dir);
    }

    /// Optional smoke (brief): the real `http_fetch` (reqwest) against a
    /// local `python3 -m http.server` fixture tree via the env override.
    /// Run with `cargo test -- --ignored`.
    #[test]
    #[ignore]
    fn local_http_server_download_smoke() {
        let root = PathBuf::from("/tmp/opencode/envk-53-smoke");
        let webroot = root.join("www");
        let bin = root.join("bin");
        let _ = std::fs::remove_dir_all(&root);
        let (asset_path, _) = release_paths(Tool::Cli, "9.9.9");
        let (tarball, sig, signer) = signed_release(Tool::Cli);
        let asset_file = webroot.join(&asset_path);
        std::fs::create_dir_all(asset_file.parent().unwrap()).unwrap();
        std::fs::create_dir_all(&bin).unwrap();
        std::fs::write(&asset_file, &tarball).unwrap();
        std::fs::write(format!("{}.minisig", asset_file.display()), &sig).unwrap();

        let mut server = std::process::Command::new("python3")
            .args(["-m", "http.server", "8137", "--bind", "127.0.0.1"])
            .current_dir(&webroot)
            .stdout(std::process::Stdio::null())
            .stderr(std::process::Stdio::null())
            .spawn()
            .expect("python3 -m http.server");
        std::env::set_var(RELEASES_BASE_URL_ENV, "http://127.0.0.1:8137/");
        // retry until the server is up (connection refused -> http_fetch Err)
        let mut outcome = Err("server never came up".to_string());
        for _ in 0..50 {
            match download_verify_install(
                Tool::Cli,
                "9.9.9",
                &bin,
                Some(std::ffi::OsStr::new("")),
                &[signer.public_key()],
                http_fetch,
            ) {
                Ok(target) => {
                    outcome = Ok(target);
                    break;
                }
                Err(e) if e.starts_with("GET") => {
                    std::thread::sleep(std::time::Duration::from_millis(100));
                    outcome = Err(e);
                }
                Err(e) => {
                    outcome = Err(e);
                    break;
                }
            }
        }
        let _ = server.kill();
        std::env::remove_var(RELEASES_BASE_URL_ENV);
        let target = outcome.expect("download via local http server");
        assert_eq!(std::fs::read(&target).unwrap(), b"fake-new-cli");
    }
}
