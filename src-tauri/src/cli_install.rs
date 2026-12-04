//! Installed-vs-bundled version check + offline install of the CLI and
//! envkey-source, ported from `public/app/client/electron/src/cli_tools.ts`.
//! Startup wiring (5.4) builds on this module; the check
//! itself is pure — `check_status` takes candidate paths, the bundled version,
//! and injectable `exists` / `read_version` closures (the 4.1/4.2 seam
//! pattern), so `cargo test` drives every verdict without a real filesystem
//! or process.
//!
//! TS semantics ported (cli_tools.ts line refs):
//! - Locating a binary is a fixed candidate-path check, not a PATH scan
//!   (`getBinPath`, :281-314): darwin/linux `/usr/local/bin`, win32
//!   `~/bin` (`getWindowsBin`, :463). envkey-source checks
//!   `envkey-source-v2` first — the name used when a v1 install must not be
//!   overwritten (:286-307) — then plain `envkey-source`.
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
//!   `getBinPath` scan): with the fork's two-dir model (system dir + `~/bin`
//!   install target) first-existing spawns an unbounded family of
//!   Outdated→install→Outdated loops — a stale or v1 candidate in the dir
//!   that wins the scan outranks the fresh install forever. `check_status`
//!   is version-major instead: `--version` on ALL existing candidates, the
//!   NEWEST decides the verdict, tie → earlier candidate (system dir first);
//!   unreadable candidates are skipped, all-unreadable → `Unknown`.
//!   Loop-class proof: the scenario tests (v1-collision, stale user `-v2`,
//!   outdated system install, missing, current) each end with re-check =
//!   `Current` after one install.
//!
//! 5.2 adds the offline install path (`install_tool` / `install_bundled_tools`),
//! ported from the TS `install` (:337-461) + `copyExecFiles` (:466-599):
//! - Install trigger (binding): ONLY `Missing | Outdated` install. A
//!   `Current` verdict — including a *newer* installed version — and
//!   `Unknown` never touch the filesystem. Porting TS's `status != Current`
//!   would silently reintroduce the downgrade.
//! - Target dir: `~/bin` on ALL platforms — deliberate deviation from the
//!   TS `install` switch (:364-377, darwin/linux `/usr/local/bin`): the task
//!   text says "user bin dir" and non-root users cannot sudo into
//!   `/usr/local/bin` (controller ruling). `candidate_paths` keeps
//!   `/usr/local/bin` first on unix so existing system installs still win,
//!   and includes the user bin dir so a completed install flips the next
//!   check to `Current` (no Missing→install→Missing loop). The `-v2` name
//!   tier checks before the plain tier across dirs, so a system-dir v1
//!   cannot outrank an installed `~/bin/envkey-source-v2` (no
//!   Outdated→install→Outdated loop).
//! - v1 collision (`install` :353-362 + `getBinPath` :286-307): when a v1
//!   `envkey-source` is installed the bundled v2 lands as
//!   `envkey-source-v2` (the TS renames the source file first; picking the
//!   target name directly is the same net result without mutating sources).
//! - Copy: the TS rm-then-copies (:543-551), leaving a window where the
//!   final name is missing or half-written; here copy-to-temp-in-dir +
//!   chmod 0o755 + rename (brief atomicity). The TS sudo-prompt retry on
//!   permission denied (:495-530) has no Tauri port — the error surfaces to
//!   the caller (5.4 UI).
//! - `es` alias (:386-455): symlink `es` -> `envkey-source` unless an `es`
//!   already resolves on PATH or exists in the bin dir; the Windows branch
//!   (sudo-prompt `mklink`, admin-gated in the TS) is skipped, marked below.
//! - PATH handling: the TS edits no shell rc files and never touches PATH —
//!   no rc mutation here either; `path_guidance` returns guidance text when
//!   the bin dir is not on PATH and `install_bundled_tools` surfaces it
//!   (the user bin dir is commonly off PATH on unix and win32 alike — the TS
//!   never needed guidance because it installed to `/usr/local/bin`).
//! - Not ported: `envkey-keytar.node` copy (:482 — Electron CLI packaging
//!   artifact; the sidecar CLI is self-contained), shell autocomplete
//!   (:87-97, :196-220 — runs the installed CLI, writes shell rc; 5.4
//!   scope), the S3 download path (5.3).

use std::ffi::OsStr;
use std::path::{Path, PathBuf};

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

/// User bin dir `~/bin` — TS `getWindowsBin` (:463) on win32
/// (`os.homedir()` reads USERPROFILE there); the fork's unix install
/// target too (controller ruling: task text "user bin dir", no sudo
/// dependency).
fn user_bin_dir() -> PathBuf {
    let home = if cfg!(windows) {
        std::env::var_os("USERPROFILE").or_else(|| std::env::var_os("HOME"))
    } else {
        std::env::var_os("HOME")
    };
    home.map_or_else(|| PathBuf::from("bin"), |h| PathBuf::from(h).join("bin"))
}

/// Candidate locations (TS `getBinPath` :281-314 + `getWindowsBin` :463):
/// unix `/usr/local/bin` then the user bin install target (controller
/// ruling); win32 `~/bin`. Since `check_status` is version-major, this
/// order is only the TIE-BREAK: system dir first within each name tier
/// (equal-version system installs still win), `-v2` tier before the plain
/// tier (TS :286-307).
pub fn candidate_paths(tool: Tool) -> Vec<PathBuf> {
    let dirs: Vec<PathBuf> = if cfg!(windows) {
        vec![user_bin_dir()]
    } else {
        vec![PathBuf::from("/usr/local/bin"), user_bin_dir()]
    };
    let ext = if cfg!(windows) { ".exe" } else { "" };
    let names: Vec<String> = match tool {
        Tool::Cli => vec![format!("envkey{ext}")],
        Tool::EnvkeySource => vec![
            format!("envkey-source-v2{ext}"),
            format!("envkey-source{ext}"),
        ],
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

/// TS `getCurrentVersion` (:316-334): `"<bin>" --version`, trimmed stdout;
/// non-zero exit is an error. The TS `exec` has no timeout, neither does
/// this — 5.4 runs the check on a background thread.
fn run_version(bin: &Path) -> Result<String, String> {
    let output = std::process::Command::new(bin)
        .arg("--version")
        .output()
        .map_err(|err| err.to_string())?;
    if !output.status.success() {
        return Err(format!("exited with {}", output.status));
    }
    Ok(String::from_utf8_lossy(&output.stdout).trim().to_string())
}

/// Tauri sidecar stem — the `externalBin` names in tauri.conf.json.
fn sidecar_stem(tool: Tool) -> &'static str {
    match tool {
        Tool::Cli => "envkey-cli",
        Tool::EnvkeySource => "envkey-source",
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

/// Bundled sidecar source for a tool, resolved in order:
/// 1. next to the running exe — packaged builds (Tauri `externalBin`
///    sidecars are bundled beside the main binary) and `tauri dev` (the
///    CLI copies them into `target/debug`);
/// 2. `src-tauri/binaries/` via compile-time `CARGO_MANIFEST_DIR` — plain
///    `cargo test` / `cargo run` from the source tree.
/// `None` when the host triple is unsupported or the file is absent.
pub fn sidecar_path(tool: Tool) -> Option<PathBuf> {
    let triple = target_triple()?;
    let name = format!(
        "{}-{triple}{}",
        sidecar_stem(tool),
        if cfg!(windows) { ".exe" } else { "" }
    );
    if let Some(exe_dir) = std::env::current_exe()
        .ok()
        .and_then(|exe| exe.parent().map(Path::to_path_buf))
    {
        let packaged = exe_dir.join(&name);
        if packaged.exists() {
            return Some(packaged);
        }
    }
    let dev = Path::new(env!("CARGO_MANIFEST_DIR"))
        .join("binaries")
        .join(&name);
    dev.exists().then_some(dev)
}

/// Install target dir — `~/bin` on all platforms (controller ruling: the
/// task text says "user bin dir"; the TS darwin/linux `/usr/local/bin`
/// switch (:364-377) would need sudo for non-root users — see module docs).
/// Always among the `candidate_paths` check locations, so a completed
/// install flips the next check to `Current`.
pub fn install_bin_dir() -> PathBuf {
    user_bin_dir()
}

/// Installed file name. `v2` implements the TS v1-collision rule
/// (`install` :353-362): bundled envkey-source lands as `envkey-source-v2`.
pub fn install_name(tool: Tool, v2: bool) -> String {
    let ext = if cfg!(windows) { ".exe" } else { "" };
    match tool {
        Tool::Cli => format!("envkey{ext}"),
        Tool::EnvkeySource if v2 => format!("envkey-source-v2{ext}"),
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
    // rename over a failed/partial copy would promote a half-written binary
    let result = std::fs::copy(&source, &tmp)
        .map_err(|e| format!("copy {} -> {}: {e}", source.display(), tmp.display()))
        .and_then(|_| {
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

/// TS `hasV1Envkeysource` (:250-273) generalized to the fork's two-dir
/// check: a plain `envkey-source` whose `--version` starts with `1.` in ANY
/// scanned dir forces the `-v2` install name — plain would either overwrite
/// the v1 (install dir) or leave the check finding the v1 first forever
/// (system dir: Outdated→install→Outdated loop). Divergence: the TS aborts
/// the whole install when a `--version` exec errors; a binary that cannot
/// answer is broken, counts as "not v1", and gets replaced.
fn envkey_source_v1_found(scan_dirs: &[PathBuf]) -> bool {
    let name = install_name(Tool::EnvkeySource, false);
    scan_dirs.iter().any(|dir| {
        let path = dir.join(&name);
        path.exists() && matches!(run_version(&path), Ok(v) if v.starts_with("1."))
    })
}

/// Dirs the v1 check must see: every dir the 5.1 candidate list reads, plus
/// `bin_dir` (the injectable install target in tests).
fn v1_scan_dirs(bin_dir: &Path) -> Vec<PathBuf> {
    let mut dirs: Vec<PathBuf> = Vec::new();
    for path in candidate_paths(Tool::EnvkeySource) {
        if let Some(dir) = path.parent() {
            if !dirs.iter().any(|d| d == dir) {
                dirs.push(dir.to_path_buf());
            }
        }
    }
    if !dirs.iter().any(|d| d == bin_dir) {
        dirs.push(bin_dir.to_path_buf());
    }
    dirs
}

/// Install target path for a tool, applying the v2-name decision to the
/// v1 found across `v1_scan_dirs` (not just the install dir — a system-dir
/// v1 must also force `-v2`, see `envkey_source_v1_found`).
fn install_target(tool: Tool, bin_dir: &Path, v1_scan_dirs: &[PathBuf]) -> PathBuf {
    let v2 = tool == Tool::EnvkeySource && envkey_source_v1_found(v1_scan_dirs);
    bin_dir.join(install_name(tool, v2))
}

/// Install one tool from its bundled sidecar into `bin_dir`, honoring the
/// 5.1 verdict: ONLY `Missing | Outdated` install (binding rule — `Current`,
/// including a newer installed version, and `Unknown` never touch the
/// filesystem; 5.4 decides what to do with `Unknown`). Returns the installed
/// path, or `None` when no install was needed.
pub fn install_tool(
    tool: Tool,
    status: &Status,
    bin_dir: &Path,
) -> Result<Option<PathBuf>, String> {
    install_tool_scanned(tool, status, bin_dir, &v1_scan_dirs(bin_dir))
}

/// Seam form (hermetic tests): the v1 scan dirs are injected so unit tests
/// never read — let alone exec — the real host candidate dirs.
fn install_tool_scanned(
    tool: Tool,
    status: &Status,
    bin_dir: &Path,
    scan_dirs: &[PathBuf],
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
    let target = install_target(tool, bin_dir, scan_dirs);
    install_binary(&source, &target)?;
    println!("[envk] installed {} -> {}", source.display(), target.display());
    if tool == Tool::EnvkeySource {
        install_es_alias(bin_dir, std::env::var_os("PATH").as_deref());
    }
    Ok(Some(target))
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

/// TS `es` alias (:386-455, install type only — the fork's only call site,
/// startup, is always "install"): symlink `es` -> `envkey-source` unless an
/// `es` already resolves on PATH or something already sits at `bin_dir/es`
/// (TS :388-407). Divergence: the TS links unconditionally, which can dangle
/// when envkey-source was never installed; here the link target must exist.
/// Failures are logged and non-fatal, as in the TS.
fn install_es_alias(bin_dir: &Path, path_var: Option<&OsStr>) -> Option<PathBuf> {
    let link = bin_dir.join("es");
    let target = bin_dir.join(install_name(Tool::EnvkeySource, false));
    if std::fs::symlink_metadata(&link).is_ok()
        || command_on_path("es", path_var)
        || !target.exists()
    {
        return None;
    }
    make_es_link(&target, &link)
}

#[cfg(unix)]
fn make_es_link(target: &Path, link: &Path) -> Option<PathBuf> {
    match std::os::unix::fs::symlink(target, link) {
        Ok(()) => Some(link.to_path_buf()),
        // TS logs and continues (`es` is a convenience alias)
        Err(err) => {
            eprintln!("[envk] `es` symlink creation failed: {err}");
            None
        }
    }
}

// WINDOWS BRANCH (host cannot test windows): the TS creates `es` with
// `mklink` through sudo-prompt (:410-446) because Windows symlinks need
// administrator rights; its failure is logged and non-fatal there. No
// sudo-prompt port exists in the fork, so skip — same observable outcome as
// the TS failure path. Upgrade path if Windows `es` matters:
// std::fs::hard_link (no admin needed on NTFS).
#[cfg(not(unix))]
fn make_es_link(_target: &Path, _link: &Path) -> Option<PathBuf> {
    None
}

/// PATH handling (brief: "mirror the TS"). The TS edits no shell rc files
/// and never touches PATH: it installed to `/usr/local/bin` (already on
/// every shell's PATH), so it needed no guidance. The fork installs to
/// `~/bin` (controller ruling), which is commonly off PATH on unix and
/// win32 alike — so: no rc mutation anywhere, and when the install dir is
/// not on `path_var`, return guidance text for the user.
pub fn path_guidance(bin_dir: &Path, path_var: Option<&OsStr>) -> Option<String> {
    let on_path = std::env::split_paths(path_var.unwrap_or_default()).any(|p| p == bin_dir);
    (!on_path).then(|| {
        if cfg!(windows) {
            format!(
                "Add {} to your PATH (System > Environment Variables) to use `envkey` in new terminals.",
                bin_dir.display()
            )
        } else {
            format!(
                "Add {} to your PATH to use `envkey` in new terminals.",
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
    /// text for the UI (`~/bin` is commonly off PATH; the TS never needed
    /// this because it installed to `/usr/local/bin`).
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
        installed.extend(install_tool(tool, status, &bin_dir)?);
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

    const CLI_CANDIDATES: &[&str] = &["/usr/local/bin/envkey"];
    const SOURCE_CANDIDATES: &[&str] = &[
        "/usr/local/bin/envkey-source-v2",
        "/usr/local/bin/envkey-source",
    ];

    #[test]
    fn bundled_versions_match_sidecar_pins() {
        // Single source of truth: releases/*-version.txt == fetch_sidecars.sh
        // pins (CLI 2.5.0, envkey-source 2.4.3).
        assert_eq!(bundled_version(Tool::Cli), "2.5.0");
        assert_eq!(bundled_version(Tool::EnvkeySource), "2.4.3");
    }

    #[test]
    fn candidate_paths_match_ts_get_bin_path() {
        if cfg!(windows) {
            return; // win32 dirs depend on USERPROFILE; logic is the same shape
        }
        let home = PathBuf::from(std::env::var_os("HOME").expect("HOME set for tests"));
        // system dir first within each name tier (existing installs win),
        // then the fork's user bin install target appended (controller
        // ruling); the -v2 tier checks before the plain tier across dirs so
        // a system v1 cannot outrank an installed ~/bin/envkey-source-v2
        assert_eq!(
            candidate_paths(Tool::Cli),
            [
                PathBuf::from("/usr/local/bin/envkey"),
                home.join("bin/envkey"),
            ]
        );
        assert_eq!(
            candidate_paths(Tool::EnvkeySource),
            [
                PathBuf::from("/usr/local/bin/envkey-source-v2"),
                home.join("bin/envkey-source-v2"),
                PathBuf::from("/usr/local/bin/envkey-source"),
                home.join("bin/envkey-source"),
            ]
        );
    }

    #[test]
    fn cli_missing_when_no_candidate_exists() {
        assert_eq!(check(CLI_CANDIDATES, "2.5.0", &[]), Status::Missing);
    }

    #[test]
    fn cli_outdated_reports_installed_and_bundled() {
        let fs = [("/usr/local/bin/envkey", Ok("2.4.9"))];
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
        let fs = [("/usr/local/bin/envkey", Ok("2.5.0"))];
        assert_eq!(check(CLI_CANDIDATES, "2.5.0", &fs), Status::Current);
    }

    #[test]
    fn cli_newer_than_bundled_is_current_not_downgraded() {
        // Divergence from TS string equality (would reinstall bundled);
        // mirrors core_proc.rs "newer running version: adopt".
        let fs = [("/usr/local/bin/envkey", Ok("3.0.0"))];
        assert_eq!(check(CLI_CANDIDATES, "2.5.0", &fs), Status::Current);
    }

    #[test]
    fn cli_unparseable_version_is_unknown() {
        let fs = [("/usr/local/bin/envkey", Ok("envkey v2.5.0 (build abc)"))];
        assert!(matches!(
            check(CLI_CANDIDATES, "2.5.0", &fs),
            Status::Unknown { .. }
        ));
        // empty output (TS `res?.trim() || false`)
        let fs = [("/usr/local/bin/envkey", Ok(""))];
        assert!(matches!(
            check(CLI_CANDIDATES, "2.5.0", &fs),
            Status::Unknown { .. }
        ));
    }

    #[test]
    fn cli_version_command_failure_is_unknown() {
        let fs = [("/usr/local/bin/envkey", Err("Permission denied"))];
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
    fn envkey_source_v2_candidate_wins_over_v1() {
        // coexisting v1 (1.x) must not shadow the -v2 install (TS :286-307)
        let fs = [
            ("/usr/local/bin/envkey-source-v2", Ok("2.4.3")),
            ("/usr/local/bin/envkey-source", Ok("1.9.0")),
        ];
        assert_eq!(check(SOURCE_CANDIDATES, "2.4.3", &fs), Status::Current);
    }

    #[test]
    fn envkey_source_falls_back_to_plain_name() {
        let fs = [("/usr/local/bin/envkey-source", Ok("2.4.2"))];
        assert_eq!(
            check(SOURCE_CANDIDATES, "2.4.3", &fs),
            Status::Outdated {
                installed: "2.4.2".into(),
                bundled: "2.4.3".into()
            }
        );
        // a v1-only install is Outdated (TS would reinstall bundled v2)
        let fs = [("/usr/local/bin/envkey-source", Ok("1.9.0"))];
        assert!(matches!(
            check(SOURCE_CANDIDATES, "2.4.3", &fs),
            Status::Outdated { .. }
        ));
    }

    #[test]
    fn envkey_source_unparseable_is_unknown() {
        let fs = [("/usr/local/bin/envkey-source", Ok("not a version"))];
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
        println!("envkey: {cli:?} (bundled {})", bundled_version(Tool::Cli));
        println!(
            "envkey-source: {source:?} (bundled {})",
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
        // controller ruling: user bin dir on all platforms (task text
        // "copy to user bin dir"; no sudo dependency)
        let home = PathBuf::from(std::env::var_os("HOME").expect("HOME set for tests"));
        assert_eq!(install_bin_dir(), home.join("bin"));
        assert_eq!(install_name(Tool::Cli, false), "envkey");
        assert_eq!(install_name(Tool::EnvkeySource, false), "envkey-source");
        assert_eq!(install_name(Tool::EnvkeySource, true), "envkey-source-v2");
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
        let sentinel = dir.join("envkey");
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
        let installed = install_tool(Tool::Cli, &Status::Missing, &dir)
            .unwrap()
            .unwrap();
        assert_eq!(installed, dir.join("envkey"));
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
        // atomicity: only the final name exists — no temp leftovers
        let names: Vec<_> = std::fs::read_dir(&dir)
            .unwrap()
            .map(|e| e.unwrap().file_name())
            .collect();
        assert_eq!(names, [std::ffi::OsString::from("envkey")]);
    }

    /// No Missing→install→Missing loop when 5.4 wires check+install: the
    /// install target is in the check's candidate list, and a fresh install
    /// into a user bin dir reads back as `Current` (real sidecar copy, real
    /// `--version` exec).
    #[cfg(unix)] // windows cannot exec the copied binary on this host
    #[test]
    fn user_bin_install_is_found_by_check() {
        assert!(candidate_paths(Tool::Cli).contains(&install_bin_dir().join("envkey")));
        let dir = temp_dir("loop");
        install_tool(Tool::Cli, &Status::Missing, &dir)
            .unwrap()
            .unwrap();
        assert_eq!(
            check_status(
                &[dir.join("envkey")],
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
        let target = dir.join("envkey");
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

    #[cfg(unix)] // the fake v1 is a sh script; windows cannot exec it
    #[test]
    fn envkey_source_v1_collision_installs_as_v2() {
        let dir = temp_dir("v1");
        let v1 = dir.join("envkey-source");
        std::fs::write(&v1, "#!/bin/sh\necho 1.9.0\n").unwrap();
        chmod_exec(&v1);
        // scan dirs injected (hermetic): the v1 sits in the install dir
        let installed =
            install_tool_scanned(Tool::EnvkeySource, &Status::Missing, &dir, &[dir.clone()])
                .unwrap()
                .unwrap();
        // TS :353-362: the bundled v2 must not overwrite the v1
        assert_eq!(installed, dir.join("envkey-source-v2"));
        assert_eq!(std::fs::read(&v1).unwrap(), b"#!/bin/sh\necho 1.9.0\n");
    }

    /// Production candidate shape for envkey-source with fake dirs — the
    /// loop-class scenario tests stay hermetic (no real host dir is read
    /// or execed; fake binaries are sh scripts, installs copy the real
    /// sidecar).
    #[cfg(unix)]
    fn source_candidates(sys: &Path, user: &Path) -> Vec<PathBuf> {
        vec![
            sys.join("envkey-source-v2"),
            user.join("envkey-source-v2"),
            sys.join("envkey-source"),
            user.join("envkey-source"),
        ]
    }

    #[cfg(unix)]
    fn fake_bin(dir: &Path, name: &str, version: &str) -> PathBuf {
        let path = dir.join(name);
        std::fs::write(&path, format!("#!/bin/sh\necho {version}\n")).unwrap();
        chmod_exec(&path);
        path
    }

    /// Loop-class scenario 1 (round-2 finding): v1 at the fake system dir,
    /// nothing in the user bin — initial check `Outdated` (newest = v1),
    /// one install lands `envkey-source-v2` in the user bin (the v1
    /// decision sees ALL candidate dirs), re-check = `Current`.
    #[cfg(unix)]
    #[test]
    fn v1_in_system_dir_forces_v2_and_closes_check_loop() {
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
        assert!(matches!(check(), Status::Outdated { .. }));
        let installed = install_tool_scanned(
            Tool::EnvkeySource,
            &Status::Missing,
            &user,
            &[sys.clone(), user.clone()],
        )
        .unwrap()
        .unwrap();
        assert_eq!(installed, user.join("envkey-source-v2"));
        assert_eq!(check(), Status::Current);
        // the v1 is never overwritten
        assert_eq!(std::fs::read(&v1).unwrap(), b"#!/bin/sh\necho 1.9.0\n");
    }

    /// Loop-class scenario 2 (round-3 finding): stale `~/bin/envkey-source-v2`
    /// older than bundled, no v1 anywhere — first-existing would find the
    /// stale `-v2` forever; version-major installs the plain name and the
    /// re-check is `Current`.
    #[cfg(unix)]
    #[test]
    fn stale_user_v2_installs_plain_and_closes_loop() {
        let sys = temp_dir("loop2-sys");
        let user = temp_dir("loop2-user");
        fake_bin(&user, "envkey-source-v2", "2.4.2");
        let check = || {
            check_status(
                &source_candidates(&sys, &user),
                bundled_version(Tool::EnvkeySource),
                |p| p.exists(),
                run_version,
            )
        };
        assert!(matches!(check(), Status::Outdated { .. }));
        let installed = install_tool_scanned(
            Tool::EnvkeySource,
            &Status::Missing,
            &user,
            &[sys.clone(), user.clone()],
        )
        .unwrap()
        .unwrap();
        // no v1 anywhere -> plain name (the v2 decision stays v1-conditional)
        assert_eq!(installed, user.join("envkey-source"));
        assert_eq!(check(), Status::Current); // newest 2.4.3 beats stale 2.4.2
    }

    /// Loop-class scenario 3 (ruling-induced): outdated plain `envkey` at
    /// the fake system dir, nothing in the user bin — install goes to the
    /// user bin, re-check = `Current` (newest wins across dirs).
    #[cfg(unix)]
    #[test]
    fn outdated_system_cli_installs_user_bin_and_closes_loop() {
        let sys = temp_dir("loop3-sys");
        let user = temp_dir("loop3-user");
        fake_bin(&sys, "envkey", "2.4.9");
        let check = || {
            check_status(
                &[sys.join("envkey"), user.join("envkey")],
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
            &[sys.clone(), user.clone()],
        )
        .unwrap()
        .unwrap();
        assert_eq!(installed, user.join("envkey"));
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
                &[sys.join("envkey"), user.join("envkey")],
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
            &[sys.clone(), user.clone()],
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
        fake_bin(&sys, "envkey", bundled);
        let check = || {
            check_status(
                &[sys.join("envkey"), user.join("envkey")],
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
                &[sys.clone(), user.clone()]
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
            ("/usr/local/bin/envkey", Err("Permission denied")),
            ("/home/u/bin/envkey", Ok("2.5.0")),
        ];
        assert_eq!(
            check(&["/usr/local/bin/envkey", "/home/u/bin/envkey"], "2.5.0", &fs),
            Status::Current
        );
        // all existing candidates unreadable (exec error or garbage) -> Unknown
        let fs = [
            ("/usr/local/bin/envkey", Err("boom")),
            ("/home/u/bin/envkey", Ok("garbage output")),
        ];
        assert!(matches!(
            check(&["/usr/local/bin/envkey", "/home/u/bin/envkey"], "2.5.0", &fs),
            Status::Unknown { .. }
        ));
    }

    #[cfg(unix)]
    #[test]
    fn es_alias_created_unless_already_on_path() {
        let dir = temp_dir("es");
        let source_bin = dir.join("envkey-source");
        std::fs::write(&source_bin, "#!/bin/sh\necho 2.4.3\n").unwrap();
        chmod_exec(&source_bin);
        let fake_path = temp_dir("es-path");
        // no `es` on the fake PATH -> link created, points at envkey-source
        let link = install_es_alias(&dir, Some(fake_path.as_os_str())).expect("link created");
        assert_eq!(link, dir.join("es"));
        assert_eq!(std::fs::read_link(&link).unwrap(), source_bin);
        // link already exists -> untouched (TS :405-407)
        assert_eq!(install_es_alias(&dir, Some(fake_path.as_os_str())), None);
        // an `es` already resolves on PATH -> no link (TS which('es') :388-403)
        let dir2 = temp_dir("es2");
        let source2 = dir2.join("envkey-source");
        std::fs::write(&source2, "#!/bin/sh\n").unwrap();
        chmod_exec(&source2);
        let path_with_es = temp_dir("es-existing");
        std::fs::write(path_with_es.join("es"), "").unwrap();
        chmod_exec(&path_with_es.join("es"));
        assert_eq!(install_es_alias(&dir2, Some(path_with_es.as_os_str())), None);
        assert!(std::fs::symlink_metadata(dir2.join("es")).is_err());
        // no envkey-source at all -> no dangling link (divergence from TS)
        let dir3 = temp_dir("es3");
        assert_eq!(install_es_alias(&dir3, Some(fake_path.as_os_str())), None);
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
            ("envkey", bundled_version(Tool::Cli)),
            ("envkey-source", bundled_version(Tool::EnvkeySource)),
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
            &[bin.join("envkey")],
            bundled_version(Tool::Cli),
            |p| p.exists(),
            run_version,
        );
        assert_eq!(status, Status::Current);
        let status = check_status(
            &[bin.join("envkey-source-v2"), bin.join("envkey-source")],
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
}
