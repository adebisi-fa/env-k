//! Version parsing/comparison shared by `core_proc` (task 4.2) and
//! `cli_install` (task 5.1) — extracted from `core_proc.rs` rather than
//! duplicated, per the 5.1 brief.

/// Parse a version into numeric components, dropping any `-prerelease`/`+build`
/// suffix. `None` if any component is non-numeric (TS `semver.valid` guard).
pub fn version_tuple(version: &str) -> Option<Vec<u64>> {
    let core = version.split(['-', '+']).next()?;
    let parts: Vec<u64> = core
        .split('.')
        .map(|p| p.trim().parse::<u64>().ok())
        .collect::<Option<_>>()?;
    (!parts.is_empty()).then_some(parts)
}

/// TS `semver.gt(cliVersion, alive)`: true iff `running` is strictly older
/// than `bundled`. Semver-ish tuple compare (brief: no new dep); missing
/// components pad with zeros ("2.5" == "2.5.0"). An unparseable `running`
/// version is never older — the TS adopts it (`semver.valid(alive)` guard,
/// core_proc.ts:20). Known divergence: a running prerelease of the bundled
/// version ("2.5.0-beta" vs "2.5.0") compares equal and is adopted; the TS
/// semver would replace it.
pub fn version_is_older(running: &str, bundled: &str) -> bool {
    let (Some(mut r), Some(mut b)) = (version_tuple(running), version_tuple(bundled)) else {
        return false;
    };
    let len = r.len().max(b.len());
    r.resize(len, 0);
    b.resize(len, 0);
    r < b
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn version_is_older_matches_ts_semver_gt() {
        assert!(version_is_older("1.0.0", "2.5.0"));
        assert!(version_is_older("2.4.9", "2.5.0"));
        assert!(version_is_older("1.0.0-beta", "2.5.0")); // suffix dropped
        assert!(!version_is_older("2.5.0", "2.5.0"));
        assert!(!version_is_older("3.0.0", "2.5.0")); // newer running: adopt
        assert!(!version_is_older("2.10.0", "2.9.0")); // tuple, not string cmp
        assert!(!version_is_older("2.5", "2.5.0")); // zero-pad missing parts
        assert!(!version_is_older("garbage", "2.5.0")); // TS semver.valid guard
    }
}
