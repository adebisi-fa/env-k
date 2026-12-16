# Spec Delta

## ADDED Requirements

### Requirement: Registered handler inventory parity

The Go API server SHALL register a handler for every action type registered by the shared and community TypeScript API handlers, including fetch handlers, while continuing to return the unregistered-action 404 for actions absent from both TS handler sets.

#### Scenario: All TS-registered actions resolve

- **WHEN** a client posts any action type registered by the shared or community TypeScript handlers
- **THEN** the Go server routes it to a handler instead of the unregistered-action 404

#### Scenario: Cloud-only actions remain unregistered

- **WHEN** a client posts an action type with no shared or community TS handler
- **THEN** the Go server returns the existing 404 unregistered-action error

### Requirement: Environment deletion action parity

The Go API server SHALL handle `DELETE_ENVIRONMENT` as an authenticated graph action: authorize deletion like TS, soft-delete the environment graph objects, hard-delete its env/changeset blobs and encrypted-key scopes, and emit the TS envkey socket/count side effects.

#### Scenario: Delete an environment

- **WHEN** an authorized user dispatches `DELETE_ENVIRONMENT` for a visible environment with current `graphUpdatedAt`
- **THEN** the server returns graph diffs with the environment deleted and removes its env/changeset blobs and encrypted keys

#### Scenario: Unauthorized environment deletion

- **WHEN** a user without delete permission dispatches `DELETE_ENVIRONMENT`
- **THEN** the server returns 403 and changes no rows

### Requirement: Environment settings update parity

The Go API server SHALL handle `UPDATE_ENVIRONMENT_SETTINGS` for a non-sub environment, requiring app environment-management permission for app environments or block environment-management permission for block environments, and update only the environment settings and `updatedAt`.

#### Scenario: Update environment settings

- **WHEN** an authorized user dispatches `UPDATE_ENVIRONMENT_SETTINGS` with settings and current `graphUpdatedAt`
- **THEN** the server returns graph diffs containing the updated settings and timestamp

#### Scenario: Sub-environment settings rejected

- **WHEN** `UPDATE_ENVIRONMENT_SETTINGS` targets a sub-environment or missing environment
- **THEN** the server returns 403 and changes no rows

### Requirement: Variable group action parity

The Go API server SHALL handle `CREATE_VARIABLE_GROUP` and `DELETE_VARIABLE_GROUP` as authenticated graph actions, creating or soft-deleting variable group objects with TS's create/delete permission checks.

#### Scenario: Create and delete a variable group

- **WHEN** an authorized user creates then deletes a variable group with current `graphUpdatedAt`
- **THEN** the create returns graph diffs adding the `variableGroup` and the delete returns graph diffs marking it deleted

#### Scenario: Unauthorized variable group change

- **WHEN** a user without variable-group permission dispatches either action
- **THEN** the server returns 403 and changes no graph objects

### Requirement: Server deletion and key revocation parity

The Go API server SHALL handle `DELETE_SERVER` and `REVOKE_KEY`: authorizing server deletion or key revocation like TS, deleting the server/generated envkey graph objects, hard-deleting the generated envkey's encrypted-key scope, and clearing its envkey socket.

#### Scenario: Delete a server with an active envkey

- **WHEN** an authorized user dispatches `DELETE_SERVER` for a server with an active generated envkey
- **THEN** the server deletes the server and envkey graph objects and their `envkey|<idPart>` rows

#### Scenario: Revoke a generated key

- **WHEN** an authorized user dispatches `REVOKE_KEY` for an active generated envkey
- **THEN** the server returns graph diffs deleting the key, removes its `envkey|<idPart>` rows, and clears its socket

#### Scenario: Unauthorized keyable action

- **WHEN** a user without server or key permission dispatches the action
- **THEN** the server returns 403 and changes no rows

### Requirement: Trusted-root update action parity

The Go API server SHALL handle `UPDATE_TRUSTED_ROOT_PUBKEY` and unauthenticated `ENVKEY_FETCH_UPDATE_TRUSTED_ROOT_PUBKEY`: process the named root replacement records, write `signedTrustedRoot` and `trustedRootUpdatedAt` to the target device, CLI user, or generated envkey, and mark per-target processing/deletion exactly like TS.

#### Scenario: Device updates its trusted root

- **WHEN** an authenticated user dispatches `UPDATE_TRUSTED_ROOT_PUBKEY` with valid replacement IDs and signed trusted root
- **THEN** the server updates the target's trusted root and marks the replacements processed for that target

#### Scenario: Envkey fetch verifies signature

- **WHEN** `ENVKEY_FETCH_UPDATE_TRUSTED_ROOT_PUBKEY` carries a valid signature over the signed fields for an existing generated envkey
- **THEN** the server processes the replacements without authentication and returns `{"type":"success"}`

#### Scenario: Missing or already processed replacement

- **WHEN** a replacement ID is missing, deleted, or already processed for the target, or the envkey fetch signature is invalid
- **THEN** the server returns TS's 404/400 replacement error or 401 invalid-signature error with no writes

### Requirement: Trusted pubkey revocation parity

The Go API server SHALL handle `REVOKE_TRUSTED_PUBKEYS` as an authenticated graph action: re-sign supplied pubkeys, delete target devices/CLI users and replacement requests, require explicit trust-chain data when replacing a root, and clear orphaned locals.

#### Scenario: Revoke a trusted device pubkey

- **WHEN** an authorized user dispatches `REVOKE_TRUSTED_PUBKEYS` with valid request/target mappings and re-signed pubkeys
- **THEN** the server returns graph diffs reflecting the signed pubkey updates and deletions

#### Scenario: Root replacement missing trust chain

- **WHEN** a request would revoke the root without a signed replacement trust chain and trusted root
- **THEN** the server returns 403 and changes no graph objects

### Requirement: Environment re-encryption action parity

The Go API server SHALL handle `REENCRYPT_ENVS` as an authenticated graph action with env-params: clear `reencryptionRequiredAt` for re-encrypted environments and per-user local re-encryption flags, stamp updated parent/environment timestamps, and apply the submitted keys/blobs through the existing env-params path.

#### Scenario: Re-encrypt environment material

- **WHEN** an authorized client dispatches `REENCRYPT_ENVS` with env keys/blobs for environments awaiting re-encryption
- **THEN** the server returns graph diffs clearing those re-encryption markers and stores the new encrypted material

#### Scenario: Unauthorized re-encryption

- **WHEN** submitted env params fail env-update authorization
- **THEN** the server returns the existing authorization error and writes nothing

### Requirement: Direct fetch action dispatch parity

The Go API server SHALL handle `FETCH_ENVKEY` posted to `POST /action` with the same unauthenticated lookup, validation, response body, and `fetchResult` semantics as `GET /fetch`, leaving existing `GET`/`HEAD /fetch` behavior unchanged.

#### Scenario: Direct FETCH_ENVKEY action returns fetch result

- **WHEN** a client posts `FETCH_ENVKEY {envkeyIdPart}` to `POST /action` for an active generated envkey
- **THEN** the server returns the same fetch result body as `GET /fetch`

#### Scenario: Direct FETCH_ENVKEY invalid id

- **WHEN** the envkey id part is malformed, missing, or hash-mismatched
- **THEN** the server returns TS's `not found` 404 error

### Requirement: Community self-hosted upgrade action parity

The Go API server SHALL register `UPGRADE_SELF_HOSTED` and `UPGRADE_SELF_HOSTED_FORCE_CLEAR` as authenticated community graph actions whose handler returns TS's `400 invalid action` error.

#### Scenario: Community upgrade action rejected

- **WHEN** an authenticated client dispatches `UPGRADE_SELF_HOSTED` or `UPGRADE_SELF_HOSTED_FORCE_CLEAR`
- **THEN** the server returns 400 with `invalid action` instead of the unregistered-action 404

#### Scenario: Community upgrade requires authentication

- **WHEN** an unauthenticated client dispatches either upgrade action
- **THEN** the server returns 401 and performs no action
