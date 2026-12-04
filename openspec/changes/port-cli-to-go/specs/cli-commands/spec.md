# Spec Delta

## Purpose

Defines the behavior contract for the envk command-line tool: command parity with the frozen 2.5.0 TS CLI, state compatibility across the swap, and static-binary distribution.

## ADDED Requirements

### Requirement: Command parity with frozen CLI
The Go CLI SHALL implement every command group and flag of the 2.5.0 TS CLI (accounts, apps, blocks, branch, devices, envs, logs, org, rbac, teams, users, core, and the remaining groups) with equivalent output, exit codes, and `--json` machine-readable mode.

#### Scenario: Differential command run
- **WHEN** the same command runs against the same API state on the TS 2.5.0 CLI and the Go CLI
- **THEN** stdout, exit code, and JSON payload are equivalent per the parity fixtures

#### Scenario: Unknown command
- **WHEN** a user runs a command group that does not exist
- **THEN** the CLI prints usage and exits non-zero, matching TS behavior

### Requirement: State compatibility
The Go CLI SHALL read and write the same on-disk config directory, keyring entries, and `ENVKEY*` environment variables as the TS CLI, so an existing TS-CLI user can switch binaries without re-login or re-registration.

#### Scenario: Swap binaries on a registered machine
- **WHEN** a machine registered by the TS CLI runs the Go CLI for the first time
- **THEN** the Go CLI finds the existing registration and operates without prompting for login

### Requirement: Core process contract
The Go CLI SHALL provide a core process satisfying the existing core-process-management contract: health answer on the configured local port, version reporting, keyring-backed auth token, and the same HTTP surface the desktop UI consumes.

#### Scenario: Desktop adopts Go core process
- **WHEN** the desktop app starts the Go core process
- **THEN** health checks, authenticated UI requests, and version reporting behave as specified in core-process-management

### Requirement: Static binary distribution
The CLI SHALL be distributed as self-contained static binaries per platform (no Node.js or other runtime dependency), each accompanied by a fork-key signature verifiable with the project's minisign public key.

#### Scenario: Run on a clean machine
- **WHEN** the binary is copied to a machine with no Node.js installed
- **THEN** `envk --version` and normal commands run without any runtime install

#### Scenario: Cross-platform builds
- **WHEN** release CI builds the CLI
- **THEN** binaries for Windows, macOS (x86_64 + aarch64), and Linux are produced from one Go toolchain and signed
