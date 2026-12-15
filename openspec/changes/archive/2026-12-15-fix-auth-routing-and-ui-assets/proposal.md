# Proposal

## Why

Self-hosted device-grant invitations fail in the Go core because `dg_` tokens are routed to the default cloud API host, and CLI-key accounts cannot authenticate follow-up API actions because the core emits only token-auth parameters. Web UI deployments also serve `index.html` for missing asset files and cache an unhashed `index.js`, so stale bundles trigger source-map errors and hide UI fixes.

## What Changes

- Decode and use the API host embedded in both `i_` invite and `dg_` device-grant tokens for load/accept/external-auth flows.
- Support CLI-key authenticated API actions in the Go core using `cliAuthParams` signed over `[userId, orgId]`, store bare `hostUrl` values, and route requests to the CLI-key account's host.
- Serve missing `/ui/` static assets as 404 instead of the SPA fallback, revalidate `index.js` since its filename is unhashed, and align deployment headers/fallback rules.
- Broaden regression tests to cover `dg_` tokens, CLI-key follow-up actions, self-hosted key host suffixes, and missing-asset/cache headers.

## Capabilities

### New Capabilities

### Modified Capabilities

- `cli-commands`: core process must honor token-embedded hosts and TS CLI-key auth semantics.
- `api-server-distribution`: server-hosted web UI must serve missing assets as 404 and avoid stale unhashed bundle caching.

## Impact

- `public/app/client/cli/internal/coreproc/server` lifecycle, auth, host resolution, and tests.
- `public/app/client/cli/internal/cmd` accept-invite and CLI-key regression tests.
- `public/app/server/internal/server` UI handler and tests; `deploy/web` cache/fallback configuration.
