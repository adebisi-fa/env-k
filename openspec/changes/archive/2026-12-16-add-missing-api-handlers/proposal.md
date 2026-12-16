# Proposal

## Why

The Go API server routes 63 of the 76 action handlers registered by the shared and community TypeScript server. The 13 missing handlers return the unregistered-action 404 instead of the TS response, breaking environment deletion/settings, server/key revocation, trusted-root updates and re-encryption, envkey fetch trusted-root updates, and community upgrade error parity.

## What Changes

- Add shared graph handlers for `DELETE_ENVIRONMENT`, `UPDATE_ENVIRONMENT_SETTINGS`, `CREATE_VARIABLE_GROUP`, and `DELETE_VARIABLE_GROUP`.
- Add keyable lifecycle graph handlers for `DELETE_SERVER` and `REVOKE_KEY`.
- Add crypto/trust handlers for `UPDATE_TRUSTED_ROOT_PUBKEY`, `REVOKE_TRUSTED_PUBKEYS`, and `REENCRYPT_ENVS`.
- Add unauthenticated fetch handler behavior for `ENVKEY_FETCH_UPDATE_TRUSTED_ROOT_PUBKEY`, including envkey signature verification and trusted-root replacement processing.
- Register `FETCH_ENVKEY` for direct action dispatch using the same fetch behavior as `GET`/`HEAD /fetch`.
- Register community `UPGRADE_SELF_HOSTED` and `UPGRADE_SELF_HOSTED_FORCE_CLEAR` stubs that authenticate and return TS's `400 invalid action`.
- Preserve TS response shapes, authorization, transaction/hard-delete effects, socket notifications, and error envelopes for each handler.

**BREAKING**: none.

## Capabilities

### New Capabilities

### Modified Capabilities

- `api-server-wire-protocol`: the Go server routes and handles all shared and community TS-registered API action handlers, including missing env, keyable, trust/crypto, fetch, and community-upgrade actions with TS parity.

## Impact

- `public/app/server/main.go`, `internal/envs`, `internal/graph`, `internal/graphaction`, `internal/api`, `internal/fetch`, `internal/server`, `internal/socket`, and related tests; new crypto/trust handler code where no Go package exists yet.
- No UI, TS core, SDK, or database schema changes.
- Deployment follows the existing `server-v*` release and Docker workflow.
