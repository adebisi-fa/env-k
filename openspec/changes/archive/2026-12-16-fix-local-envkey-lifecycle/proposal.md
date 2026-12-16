# Proposal

## Why

Two local-key problems surfaced after moving an account to a different server
and initializing a project:

- `envk-source` kept generating auto local ENVKEYs (multiple `<hostname>` keys
  for the same app/environment) when the cached key stopped working. Each
  `ENVKEY invalid` recovery revokes/clears the app key file and creates another
  key, leaving the old ones behind.
- When `envkey` was not on `PATH`, the envk-source auto-key path returned an
  empty key without an error, so a project with a valid `.envkey` failed with
  `ENVKEY missing` — indistinguishable from a missing config file.

## What Changes

- `envk local-keys create --auto` (the envk-source path) SHALL revoke existing
  auto-generated keys with the same app/environment/name before creating the
  replacement, so regenerations keep exactly one key and never touch manual
  keys.
- `envk-source` SHALL report a missing `envkey` CLI explicitly instead of the
  misleading `ENVKEY missing`, and SHALL NOT delete the cached app key file when
  no CLI is available to mint a replacement.
- Document that local ENVKEYs are server-bound across a `set-host` migration.

## Capabilities

### New Capabilities

- `envkey-source-runtime`: `envk-source` local-key bootstrap and diagnostics.

### Modified Capabilities

- `cli-commands`: auto-generated local keys are replaced instead of accumulated.

## Impact

- `public/sdks/envkey-source/env/env.go`, `cmd/run.go`, tests,
  `public/app/client/cli/internal/cmd/localkeys.go`, `internal/coreproc/state.go`,
  CLI README and CLI reference.
