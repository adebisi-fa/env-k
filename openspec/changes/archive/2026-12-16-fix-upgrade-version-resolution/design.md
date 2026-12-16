# Design

## Context

Two resolution paths exist for "what is the latest version":

1. Installers (`docs-site/public/*/install.sh`) read
   `https://env-k.dev/<component>/version.txt` first and only then query the
   GitHub release list.
2. Self-update (`envk upgrade`, `envk-source upgrade`) queried the GitHub API
   directly, with no pointer-file step.

Both paths, plus docs-deploy stamping and several CI workflows, assumed the
GitHub release list is newest-first and used `head -1`. The API currently
returns `cli-v2.9.9` before `cli-v2.9.10` and `cli-v2.9.11`, so that assumption
produced a stale latest version: self-update claimed 2.9.9 was latest while
2.9.11 was installed, and the pointer file itself was stamped as 2.9.9.

## Goals / Non-Goals

**Goals:**
- Routine upgrades do not touch the rate-limited GitHub API.
- Every consumer derives the same latest version from an unordered release
  list.
- No behavior change for explicit pins or version-URL overrides.

**Non-Goals:**
- Change the installer behavior that already prefers pointer files.
- Add a new release metadata service or cache.

## Decisions

- Add `Options.VersionURL` to self-update and set it per component
  (`https://env-k.dev/cli/version.txt`,
  `https://env-k.dev/source/version.txt`). Resolution order: explicit
  `*_VERSION_URL`, then `VersionURL`, then GitHub API. Pointer failures fall
  through silently; an explicit override failure is still an error.
- Select the maximum version among matching tags with the existing
  `IsNewer`/`parseVersion` helpers (`newestVersion`). This makes the result
  independent of release-list order and keeps prerelease/suffix handling in one
  place.
- Use `sort -V` in Ubuntu-only CI, and portable numeric `sort -t. -k1,1n ...`
  in installers that must also run on macOS/BSD.

## Risks / Trade-offs

- [A stale pointer file hides a newer release] -> docs-deploy regenerates it on
  every release event and hourly; its stamping now chooses the true maximum, and
  an explicit version URL or pin still overrides it.
- [Numeric sort misorders non-semver tags] -> release tags are `x.y.z` by
  policy; the release artifact version check remains the authority.
