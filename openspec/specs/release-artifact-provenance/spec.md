# release-artifact-provenance Specification

## Purpose

Records where shipped bytes come from. Every release artifact is built from this
repository, with exactly one documented exception for the last upstream-built
artifact, so nobody reintroduces a fetch from the dead upstream bucket or signs
foreign bytes with the fork key.

## Requirements

### Requirement: All release artifacts are built from this repository
Every artifact published by a release workflow (CLI, server, desktop, source)
SHALL be built from the tagged checkout. No release workflow SHALL download
prebuilt binaries from an upstream or third-party host. The desktop sidecars
(`envk-cli`, `envk-source`) are built per target triple by
`scripts/release/build_sidecar.sh` and `scripts/release/build_source_sidecar.sh`
respectively, so every desktop target ships both sidecars with no sha256 pin and
no artifact mirror to maintain.

#### Scenario: Desktop leg builds both sidecars
- **WHEN** a desktop release leg runs for any supported target triple
- **THEN** both sidecar binaries are produced from the checkout and bundled, and no network fetch of sidecar bytes occurs

#### Scenario: Upstream fetch reintroduced
- **WHEN** a release workflow adds a step that downloads a prebuilt binary
- **THEN** CI fails (the cli-producer guard and review policy reject it), because upstream hosts are no longer trustworthy or reachable

### Requirement: The source build is gated by the crypto corpus
`envk-source` is a fork rebuild of the upstream Go fetcher. Its release SHALL
run the module's test suite — the corpus recorded from the TypeScript
implementation — before any artifact is built or signed, so a wire-compatibility
regression cannot be signed, let alone published.

#### Scenario: Corpus failure blocks the release
- **WHEN** `go test ./...` in `public/sdks/envkey-source` fails on a `source-v*` tag
- **THEN** the workflow fails before building, and nothing is signed or published

### Requirement: Upstream-key exception for the pinned 2.4.3 artifact
The installer SHALL accept the upstream minisign key only for version 2.4.3,
the last upstream-built artifact, and only for the version pinned as the trust
anchor. Every other version SHALL verify against the fork key exclusively.

#### Scenario: Fork version presented with an upstream signature
- **WHEN** an artifact newer than the pinned 2.4.3 carries only an upstream-key signature
- **THEN** the installer rejects it

#### Scenario: Pinned upstream artifact still installs
- **WHEN** a user installs the pinned 2.4.3 bytes that were verified against the upstream key when they were fetched
- **THEN** the installer accepts them, so existing deployments do not break
