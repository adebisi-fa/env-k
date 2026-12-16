# Proposal

## Why

`envk upgrade` and `envk-source upgrade` always called
`https://api.github.com/repos/adebisi-fa/env-k/releases?per_page=100`, even
though the installers already prefer the `env-k.dev/<component>/version.txt`
pointer files. Shared networks exhaust the unauthenticated 60-requests-per-hour
limit, so checks and upgrades failed or fell back unpredictably.

The release list is also not reliably ordered newest-first. It currently lists
`cli-v2.9.9` before `cli-v2.9.10` and `cli-v2.9.11`. Every consumer that took the
first matching tag therefore reported a stale latest version: `envk upgrade
--check` said `latest cli-v2.9.9` on CLI 2.9.11, and docs-deploy stamped the
same stale value into `https://env-k.dev/cli/version.txt`.

## What Changes

- Upgrades resolve the version from their component's pointer file first, then
  fall back to the GitHub release list only when the pointer is unavailable.
- Explicit `ENVKEY_CLI_VERSION_URL` / `ENVK_SOURCE_VERSION_URL` overrides still
  win and still fail loudly when invalid.
- Release-list consumers select the highest matching semantic version instead
  of the first matching tag: self-update, docs-deploy stamping, installer
  fallbacks, Docker image resolution, desktop bundling, and the source sidecar
  build.

## Capabilities

### New Capabilities

### Modified Capabilities

- `release-versioning`: upgrades prefer the pointer file, and "newest" means the
  highest version among matching tags, not the first entry in the release list.

## Impact

- `public/sdks/envkey-source/selfupdate`, CLI and source `upgrade` commands.
- `docs-site` installers and `.github` release/docs workflows.
- No wire, schema, or storage changes.
