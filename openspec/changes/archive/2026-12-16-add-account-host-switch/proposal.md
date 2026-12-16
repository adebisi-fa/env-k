# Proposal

## Why

Operators moving a deployment from the TypeScript community API to the Go
`envk-server` currently have to hand-edit the encrypted local state to change
each account's API host, or re-onboard every device. The stored `hostUrl` is the
only thing the core uses to choose the API and WebSocket origin, and it is
per-account (one device can hold accounts for several organizations and hosts).
A supported switch is the client-side half of the migration.

## What Changes

- Add `envk accounts set-host <host>` with `--account`/`--org`, plus `--all` and
  `--from <host>` for bulk migration across stored accounts.
- Add a fork-local core action `envkey/client/SET_ACCOUNT_HOST` that validates
  and normalizes the host, updates the account's `hostUrl`, and clears cached
  remote state (graph, trust roots, envs/changesets, fetch timestamps) while
  preserving identity material (device key, account private key, token,
  user/org/device ids) and local pending work.
- Normalize input to the bare `host[:port]` form both server and CLI use, and
  reject non-HTTPS schemes, paths, queries, fragments, userinfo, and whitespace.
- Document the migration command and its limits (migrated database vs fresh
  server; CLI-key accounts embed their host).

## Capabilities

### New Capabilities

### Modified Capabilities

- `cli-commands`: the CLI/core can repoint stored accounts at a different API
  host without re-onboarding devices.

## Impact

- `public/app/client/cli/internal/coreproc/host.go`,
  `internal/coreproc/server/sethost.go`, `internal/coreproc/server/actions.go`,
  `internal/cmd/sethost.go`, `internal/cmd/accounts.go`, tests, CLI README
  and the CLI reference page.
- No server, UI, or schema changes.
