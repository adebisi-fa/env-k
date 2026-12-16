# Proposal

## Why

The Go core's API proxy required an account id for every action, including actions whose TypeScript registration is unauthenticated. Fresh UI sign-up/sign-in dispatches `CREATE_EMAIL_VERIFICATION` and `CHECK_EMAIL_TOKEN_VALID` before any account context exists, so the core failed with `Action requires authentication.` and the UI could not send an email verification. It also bypassed `context.hostUrl` for unauthenticated actions when resolving the API host.

## What Changes

- Skip the account requirement in the core API proxy for actions registered as unauthenticated.
- Route unauthenticated actions through the same host resolution as TS: `context.hostUrl`, then the account's stored host, then the default cloud host.
- Guard graph-response application when an unauthenticated action has no account slice.

## Capabilities

### New Capabilities

### Modified Capabilities

- `cli-commands`: Go core process unauthenticated actions dispatch without an account context and honor `context.hostUrl`.

## Impact

- `public/app/client/cli/internal/coreproc/server/proxy.go` and regression tests in `actions_test.go`.
