//! Installed-vs-bundled version check for the CLI and envkey-source, ported
//! from the check path of `public/app/client/electron/src/cli_tools.ts`.
//! Install (5.2) and startup wiring (5.4) build on this module; the check
//! itself is pure — `check_status` takes candidate paths, the bundled version,
//! and injectable `exists` / `read_version` closures (the 4.1/4.2 seam
//! pattern), so `cargo test` drives every verdict without a real filesystem
//! or process. No install logic, no PATH mutation here (brief).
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

/// Candidate install locations, in priority order (TS `getBinPath`
/// :281-314 + `getWindowsBin` :463). envkey-source checks the `-v2` name
/// first so a coexisting v1 install is not mistaken for the bundled tool.
pub fn candidate_paths(tool: Tool) -> Vec<PathBuf> {
    let dir: PathBuf = if cfg!(windows) {
        // TS path.resolve(os.homedir(), "bin"); os.homedir() reads
        // USERPROFILE on win32.
        std::env::var_os("USERPROFILE")
            .or_else(|| std::env::var_os("HOME"))
            .map_or_else(|| PathBuf::from("bin"), |home| PathBuf::from(home).join("bin"))
    } else {
        PathBuf::from("/usr/local/bin")
    };
    let ext = if cfg!(windows) { ".exe" } else { "" };
    match tool {
        Tool::Cli => vec![dir.join(format!("envkey{ext}"))],
        Tool::EnvkeySource => vec![
            dir.join(format!("envkey-source-v2{ext}")),
            dir.join(format!("envkey-source{ext}")),
        ],
    }
}

/// Pure decision (the injectable seam): first existing candidate wins; its
/// `--version` output is compared to `bundled`. No FS or process access —
/// production wires the real ones in `check_tool`.
pub fn check_status(
    candidates: &[PathBuf],
    bundled: &str,
    mut exists: impl FnMut(&Path) -> bool,
    mut read_version: impl FnMut(&Path) -> Result<String, String>,
) -> Status {
    let Some(bin) = candidates.iter().find(|p| exists(p)) else {
        return Status::Missing;
    };
    let installed = match read_version(bin) {
        Ok(version) => version,
        Err(err) => {
            return Status::Unknown {
                reason: format!("`{}` --version failed: {err}", bin.display()),
            }
        }
    };
    if version_tuple(&installed).is_none() {
        return Status::Unknown {
            reason: format!("unparseable `--version` output {installed:?}"),
        };
    }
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
        assert_eq!(
            candidate_paths(Tool::Cli),
            [PathBuf::from("/usr/local/bin/envkey")]
        );
        // -v2 checked first (TS cli_tools.ts:286-307)
        assert_eq!(
            candidate_paths(Tool::EnvkeySource),
            [
                PathBuf::from("/usr/local/bin/envkey-source-v2"),
                PathBuf::from("/usr/local/bin/envkey-source")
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
}
