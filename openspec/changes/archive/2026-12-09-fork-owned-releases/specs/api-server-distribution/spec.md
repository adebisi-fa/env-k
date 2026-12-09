# Spec Delta

## Purpose

Names the server release artifact the way the installers and the release
workflow already treat it, and records the gate that stops a tag from publishing
bytes that claim a different version.

## ADDED Requirements

### Requirement: Release artifact naming
Server releases SHALL publish `envk-server_<version>_<os>_<arch>.tar.gz` with
the `envk-server` binary at the archive root, a detached `.minisig` made with
the server minisign key, and a `SHA256SUMS` covering the tarballs. The version
in the file name SHALL equal the version the binary reports.

#### Scenario: Install from a release
- **WHEN** an operator downloads a server release tarball and verifies its signature
- **THEN** extracting it yields `envk-server` at the archive root, ready to run

#### Scenario: Unsigned artifact is refused
- **WHEN** a tarball has no `.minisig` or its signature does not verify
- **THEN** the installer aborts before extracting anything

### Requirement: Tag-vs-binary version gate
The server release workflow SHALL derive the release version from the
`server-v<version>` tag, stamp it into the binary at build time, and refuse to
publish unless the built binary's `--version` output equals the tag's version.

#### Scenario: Tag disagrees with the build
- **WHEN** the built binary reports a version other than the tag's
- **THEN** the workflow fails and no artifact is published

#### Scenario: Manual dispatch without a tag
- **WHEN** the workflow runs from a manual dispatch rather than a tag
- **THEN** it builds with a non-release version label and publishes nothing
