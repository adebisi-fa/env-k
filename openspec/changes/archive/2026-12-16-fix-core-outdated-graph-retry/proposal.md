# Proposal

## Why

Regenerating a pending invitation failed with `400 client graph outdated`. The
server correctly rejects a graph action whose `graphUpdatedAt` is stale, but the
TypeScript core recovers by refreshing the session and re-dispatching the action
once. The Go core surfaced the error instead, so any concurrent change (another
tab, another device, or a stale cached graph after an offline/manual host edit)
broke ordinary actions such as `INVITE_USERS`.

## What Changes

- Detect the API's `400 client graph outdated` rejection in the core action
  dispatcher.
- Wait up to the TypeScript jitter (200ms), refresh the account session
  (`GET_SESSION`) or re-authenticate a CLI key, then re-run the action once.
- Keep custom-auth onboarding flows (invite/device-grant/recovery accept)
  unchanged: they have no session to refresh.
- Add a regression test that fails the first `BULK_GRAPH_ACTION` and verifies the
  retried request carries the refreshed `graphUpdatedAt`.

## Capabilities

### New Capabilities

### Modified Capabilities

- `cli-commands`: the Go core process recovers from the API's stale-graph
  rejection like the TypeScript core.

## Impact

- `public/app/client/cli/internal/coreproc/server/actions.go` and a new
  `outdated.go` helper, plus tests.
