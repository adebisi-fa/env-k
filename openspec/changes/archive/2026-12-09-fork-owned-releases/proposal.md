# Proposal

## Why

Four version strings used to be kept in agreement by hand — a source constant,
the installer's baked default, the desktop's embedded pin, and the release tag —
and nothing enforced that they agreed. Distribution names were a migration
artifact (`envkey-server-go` existed only to distinguish the Go port from the
webpack TS server, which is no longer a production runtime), and the source
sidecar was the one component the fork did not build: it was fetched from an
upstream S3 bucket that was deleted when the project wound down, with only the
linux x86_64 bytes ever recoverable. That left three of the four desktop legs
unable to ship a source sidecar at any version, marked `continue-on-error` as a
permanent state.

None of this was specified anywhere. The specs named `envkey-source`, said
nothing about compatibility aliases, and never recorded where artifacts come from
or which version is authoritative — so a new contributor could reasonably add a
fifth hand-edited version string, or reintroduce an upstream fetch.

## What Changes

- **Naming:** distribution artifacts are `envk-server_<ver>_<os>_<arch>.tar.gz`
  and `envk-source_<ver>_<os>_<arch>.tar.gz`; the desktop installs `envk` and
  `envk-source`, each with an `envkey` / `envkey-source` compatibility alias
  beside it. Wire identifiers (`ENVKEY`, `envkey/api/*`, token format, keyring
  names, DB schema) are untouched — this is distribution naming only.
- **Versioning:** the release tag is the only version a human types. Each
  component's binary is stamped from the tag with `-ldflags -X`, and the release
  fails unless the built artifact's `--version` prints the tag. The two text
  anything that must know "latest" before a binary can run resolves it from the
  release list by tag prefix — publishing a release is the only write, and no
  pointer file is committed, generated or pushed.
- **Installers:** served from the product domain
  (`https://env-k.dev/<artifact>/install.sh`), resolving their default version
  from the release list and verifying every download with minisign before
  extraction.
- **Provenance:** the fork builds `envk-source` from `public/sdks/envkey-source`
  instead of fetching it. The crypto corpus runs before anything is signed. The
  upstream minisign key is accepted for 2.4.3 only — the last upstream-built
  artifact. Both desktop sidecars are built from the checkout, so the pins, the
  artifact-mirror requirement and the `continue-on-error` tolerance are gone.

## Capabilities

- `cli-tool-install` — MODIFIED: installs `envk` / `envk-source`. ADDED: the
  compatibility alias rules, which are new normative behavior with real
  do-not-break constraints.
- `api-server-distribution` — ADDED: the artifact naming contract and the
  tag-vs-binary gate.
- `release-versioning` (new) — tag-per-component, the artifact as the proof,
  release-list resolution, and what a new component must do to join the scheme.
- `release-artifact-provenance` (new) — where shipped bytes come from, and the
  one upstream-key exception.

## Impact

Implemented and pushed ahead of this change record (`548ac56..a491a07`); this
change is the spec pass that makes it the documented contract. Affected:
`docs-site/public/{cli,server,source,web-ui}/install.sh`,
`scripts/release/{build,deploy}_server.sh`, `build_cli_artifacts.sh`,
`build_source.sh`, `build_source_sidecar.sh`, `fetch_sidecars.sh` (now local-dev
only), `.github/workflows/{cli,server,source,desktop}-release.yml`,
`src-tauri/src/cli_install.rs`, `docs/versioning.md`.

Open items are operational, not code: the first `cli-v*` / `server-v*` /
`source-v*` tags have never been pushed, so the installers' release-list lookup
has no published target yet.
