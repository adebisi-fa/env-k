# envkey-source-runtime Specification

## Purpose
Defines how `envk-source` bootstraps and diagnoses local ENVKEYs when it runs an app from `.envkey`, an `.env` file, or an explicit ENVKEY.

## Requirements

### Requirement: envk-source auto local-key diagnostics

`envk-source` SHALL locate `.envkey` and its app-local ENVKEY file as before,
and when it must mint a local key it SHALL run the `envkey` CLI from `PATH`. If
the CLI is not available it SHALL fail with an explicit message naming the
missing CLI and SHALL NOT delete the cached app ENVKEY file first.

#### Scenario: CLI missing on PATH

- **WHEN** `.envkey` is present, no app-local ENVKEY exists, and `envkey` is not on `PATH`
- **THEN** `envk-source` reports that the envkey CLI is missing instead of `ENVKEY missing`

#### Scenario: Invalid cached ENVKEY without CLI

- **WHEN** the cached app ENVKEY is rejected and `envkey` is not on `PATH`
- **THEN** the cached file is left in place and the error names the missing CLI
