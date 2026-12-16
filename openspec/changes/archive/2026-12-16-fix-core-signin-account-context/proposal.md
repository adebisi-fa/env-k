# Proposal

## Why

A fresh UI sign-in dispatch on `/sign-in/:accountId` sends the account id in the action payload (`payload.accountId`) but may have no selected account in the request context (`context.accountIdOrCliKey`). The Go core's `CREATE_SESSION` handler resolved the account from the request context instead of the payload, so sign-in failed with `Invalid account` before calling the API. TypeScript resolves auth and the success/failure state context from `payload.accountId`.

## What Changes

- Resolve `CREATE_SESSION`'s account, auth record, signing key, host, and post-response state updates from `payload.accountId`, matching TS.
- Compute the `CREATE_SESSION` success or failure response diffs against the payload account while preserving the pre-dispatch request context.
- Add a regression test that dispatches `CREATE_SESSION` through the core HTTP action route with no `context.accountIdOrCliKey`.

## Capabilities

### New Capabilities

### Modified Capabilities

- `cli-commands`: Go core process create-session sign-in uses the payload account id and returns diffs for that account.

## Impact

- `public/app/client/cli/internal/coreproc/server/create_session.go`, `actions.go`, and `create_session_test.go`.
