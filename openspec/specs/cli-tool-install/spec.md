# cli-tool-install Specification

## Purpose

Defines how the desktop app installs and updates the `envk` CLI and `envk-source` binaries on the user's machine, including artifact signature verification.

## Requirements

### Requirement: Install missing or outdated CLI tools on startup
On startup the app SHALL check whether the `envk` CLI and `envk-source` are
installed and current; if either is missing or older than the version the app
bundles, it SHALL install the bundled versions in the background without
blocking the UI.

#### Scenario: CLI not installed
- **WHEN** the app starts and no CLI is installed on the machine
- **THEN** the bundled CLI is installed and becomes available on the user's PATH

#### Scenario: CLI outdated
- **WHEN** the installed CLI version differs from the version bundled with the app
- **THEN** the app upgrades the installed CLI to the bundled version

#### Scenario: Legacy install from before the rename
- **WHEN** the app starts and the machine has only the pre-rename `envkey` CLI installed
- **THEN** the fork-named `envk` is treated as missing, installed, and the legacy binary is left in place

### Requirement: Signature verification of downloaded artifacts
Any release artifact the app downloads for installation SHALL be verified against the project's minisign public key before it is executed or installed; a failed verification MUST abort that installation. Verification SHALL NOT be skippable: if verification cannot be performed, the install MUST fail.

#### Scenario: Tampered artifact
- **WHEN** a downloaded artifact's signature does not verify
- **THEN** the artifact is discarded and not installed

#### Scenario: Verifier unavailable
- **WHEN** the artifact cannot be verified (missing verifier or key)
- **THEN** the installation fails closed rather than installing unverified

### Requirement: Bundled binaries as install source
The app SHALL be able to install the `envk` CLI and `envk-source` entirely from binaries bundled in the app package, so installation works without network access.

#### Scenario: Offline install
- **WHEN** the app starts with no network access and no CLI installed
- **THEN** the bundled `envk` CLI and `envk-source` are installed from the app package

### Requirement: Compatibility aliases for the pre-rename names
For each installed tool the app SHALL create the pre-rename name beside it —
`envkey` for `envk`, `envkey-source` for `envk-source` — as a symlink where
symlinks work and a copy where they do not. An alias SHALL never overwrite an
existing real file at the alias path, and SHALL be skipped when the alias name
already resolves on `PATH` to a different binary.

#### Scenario: Alias created beside a fresh install
- **WHEN** the app installs `envk-source` into the tool directory
- **THEN** `envkey-source` resolves to the same binary and `envkey-source --version` reports the installed version

#### Scenario: Upstream install is not clobbered
- **WHEN** a real `envkey-source` binary from another source already exists on `PATH`
- **THEN** no alias is created, the existing binary is untouched, and the fork-named tool is still installed

#### Scenario: Alias path occupied by a foreign file
- **WHEN** a non-alias file already exists at the alias path
- **THEN** the installer leaves it alone and reports the skip rather than replacing it
