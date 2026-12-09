# Spec Delta

## Purpose

One version is typed by a human per release — the tag. Everything else is
derived from it, and the built artifact is the proof. This exists because four
hand-synced version strings drifted before, and nothing failed when they did.

## ADDED Requirements

### Requirement: Tag-per-component versioning
Each shippable component SHALL release on its own cadence with a prefixed tag
(`cli-v`, `server-v`, `desktop-v`, `source-v`) carrying a semantic version. No
unprefixed `v*` tags SHALL be used, since with several components in one
repository an unprefixed tag does not say what it releases.

#### Scenario: Release a component
- **WHEN** a `cli-v2.5.1` tag is pushed
- **THEN** the CLI release workflow builds, signs and publishes version 2.5.1 and nothing else is released

#### Scenario: Components release independently
- **WHEN** only the server changes
- **THEN** a `server-v*` tag releases the server without forcing a new CLI or desktop version

### Requirement: The artifact proves its version
A release workflow SHALL stamp the tag's version into the built artifact and
SHALL fail before publishing unless the artifact itself reports that version.
Comparing version strings across source files, installer defaults or pin files
SHALL NOT be the gate, since those can agree while the artifact disagrees.

#### Scenario: Stamped artifact
- **WHEN** a release artifact is built from a tag
- **THEN** running its `--version` prints exactly the tag's version, and a mismatch aborts the release

### Requirement: Generated version pointers
Any version a consumer must know before a binary can be executed SHALL live in a
file written by the release workflow, never hand-edited. This covers the
installer's default version and the version the desktop and server embed or read
at build time.

#### Scenario: Release moves the pointer
- **WHEN** a component release publishes successfully
- **THEN** the workflow writes the new version to the pointer files and pushes them, and no human edited a version file

#### Scenario: Pointer unreachable at install time
- **WHEN** an installer cannot resolve the pointer and no explicit version was supplied
- **THEN** it fails with an actionable message rather than installing an arbitrary version

### Requirement: Installers served from the product domain
Each component SHALL expose a curl-able installer at
`https://env-k.dev/<artifact>/install.sh` that verifies every download against
the project's minisign key before extracting, and SHALL resolve its default
version from the published pointer while still accepting an explicit override.

#### Scenario: Documented one-liner installs the current release
- **WHEN** an operator runs the documented curl one-liner with no environment set
- **THEN** the installer resolves the current version, downloads it, verifies the signature and installs it

#### Scenario: Signature verification cannot run
- **WHEN** the verifier is unavailable on the target machine
- **THEN** the installer aborts rather than installing an unverified artifact
