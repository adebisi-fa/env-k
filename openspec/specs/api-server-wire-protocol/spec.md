# api-server-wire-protocol Specification

## Purpose
Defines the API server's frozen wire contract — action dispatch, REST surface, auth/crypto verification, WebSocket messages, response bodies, and error shapes — that existing clients depend on and the Go port must reproduce.

## Requirements

### Requirement: Action dispatch by namespaced type
The API server SHALL route every `POST /action` request to the handler registered for the request's namespaced action type (`envkey/api/<NAME>`), independent of HTTP method and path.

#### Scenario: Registered action is handled
- **WHEN** a `POST /action` carries a registered action type
- **THEN** the server runs that action's handler and returns its response

#### Scenario: Dispatch keys on type not path
- **WHEN** two different action types arrive on the same `POST /action` path
- **THEN** each is routed to its own handler, not the first match

### Requirement: Unregistered action types are refused
The API server SHALL return the same 404 "No handler matched the API action type" error for an action type with no registered handler, including the cloud-only types this fork never implemented.

#### Scenario: Unknown type 404
- **WHEN** a `POST /action` carries an action type with no handler
- **THEN** the server responds 404 with the "No handler matched the API action type" error and runs no handler

### Requirement: Response body and status parity
For every captured request, the Go server's HTTP response SHALL match the TS server's status and JSON body semantically, and raw-text bodies byte-for-byte, excluding per-connection transport headers.

#### Scenario: JSON body semantic equality
- **WHEN** the server returns a JSON body
- **THEN** it is deeply equal to the TS capture; key order is not significant (clients parse JSON)

#### Scenario: Raw-text body preserved
- **WHEN** the TS server returns a non-JSON body (e.g. `GET /` → `API OK`) with no Content-Type
- **THEN** the Go server returns the same bytes and adds no Content-Type

#### Scenario: Volatile headers excluded
- **WHEN** responses are compared for parity
- **THEN** `date`, `connection`, `keep-alive`, and `content-length` are not part of the comparison

### Requirement: Error-shape parity
The API server SHALL return error responses with the same status codes and error envelope shape (code, message, name) as the TS server for unauthorized, forbidden, not-found, validation, and server-error cases.

#### Scenario: Validation error shape
- **WHEN** an action payload fails schema validation
- **THEN** the server responds with the same status and error envelope the TS server returns

#### Scenario: Unauthorized shape
- **WHEN** a request fails authentication
- **THEN** the server responds with the TS server's 401 error envelope and performs no action

### Requirement: Authentication signature verification
The API server SHALL authenticate requests by verifying the same Ed25519 signatures over the same signed-payload formats as the TS server (device/cli token signatures, invite/device-grant/recovery-key pointer hashes), and SHALL reject any request whose signature or hash does not validate.

#### Scenario: Valid device signature authenticates
- **WHEN** a request carries a valid Ed25519 signature over the token/userId/orgId/deviceId payload for the device's registered pubkey
- **THEN** the request is authenticated as that device

#### Scenario: Tampered signature rejected
- **WHEN** a request carries a signature that does not verify against the stored pubkey
- **THEN** the server responds 401 and performs no action

### Requirement: Zero-knowledge blob storage
The API server SHALL store and return encrypted key and env blobs opaquely, without decrypting them, matching the TS server's zero-knowledge behavior.

#### Scenario: Opaque blob round-trip
- **WHEN** a client stores an encrypted key or env blob and later fetches it
- **THEN** the server returns the same opaque blob it stored and never reads its plaintext

### Requirement: Optimistic-concurrency conflict
The API server SHALL detect concurrent graph modification using the same `graphUpdatedAt` check and locking as the TS server, and SHALL reject the losing write with the same conflict error.

#### Scenario: Stale graph write rejected
- **WHEN** an action's write is based on a graph version older than the committed one
- **THEN** the server responds with the TS server's "client graph outdated" conflict and applies no partial write

### Requirement: WebSocket message formats
The API server's WebSocket server SHALL authenticate the upgrade via the Authorization header and deliver the same message formats as the TS server: JSON org-update messages to device sockets and `"{index}|{totalConnections}"` to envkey sockets, with the same close codes and heartbeat.

#### Scenario: Device socket org update
- **WHEN** an org changes and a device socket is connected
- **THEN** the socket receives a JSON org-update message naming the changed action types

#### Scenario: Envkey socket update message
- **WHEN** a connected envkey's data changes
- **THEN** it receives a plaintext `{index}|{totalConnections}` message

#### Scenario: Forbidden handshake closed
- **WHEN** a WebSocket upgrade presents invalid auth
- **THEN** the server closes the connection with the forbidden close code

### Requirement: REST surface parity
The API server SHALL serve the same non-action HTTP surface as the TS server: `GET /health`, `GET /db-health`, `GET /`, and `GET`/`HEAD /fetch` (the latter requiring a valid signed source IP).

#### Scenario: Health endpoint
- **WHEN** `GET /health` is called
- **THEN** the server returns the same ok body as the TS server

#### Scenario: Fetch HEAD requires signed source IP
- **WHEN** `HEAD /fetch` is called without a valid signed source IP
- **THEN** the server refuses it as the TS server does

### Requirement: Graph action key cleanup parity

The Go API server SHALL delete encrypted-key rows on the same graph actions as the TS server: replaced expired device grants and accepted device grants SHALL drop grant key material, and app access changes/deletion SHALL hard-delete keys users lose through the app or its connected blocks.

#### Scenario: Device grant replacement or acceptance

- **WHEN** a device grant is replaced after expiry or accepted into a device
- **THEN** the grant's encrypted-key rows are hard-deleted via its grant id key namespace

#### Scenario: App access removal

- **WHEN** an app access grant changes to a role with fewer permissions or is removed, or the app is deleted
- **THEN** affected users' encrypted-key rows that no longer pass authorization are hard-deleted

### Requirement: Group-based app and block authorization parity

The Go API server SHALL resolve app roles and app/block connections through group associations matching TS precedence, including direct app-user-group, app-group-user, app-group/user-group and app-block group combinations.

#### Scenario: Role through user group

- **WHEN** a user belongs to a group granted an app role
- **THEN** the user's app role and environment permissions include that group role

#### Scenario: Block connection through app and block groups

- **WHEN** an app and block are linked via app/block group associations
- **THEN** block permissions and connected app/block lookups include that connection

### Requirement: Email verification token check parity

The Go API server SHALL register and handle `CHECK_EMAIL_TOKEN_VALID` without authentication, validating an active email-verification row for the normalized email and token without consuming it, and returning the TS response body or error shape.

#### Scenario: Active token accepted

- **WHEN** `CHECK_EMAIL_TOKEN_VALID` receives an email and token matching an active verification row
- **THEN** the server responds 200 with `{"type":"success"}` and leaves the verification row unconsumed

#### Scenario: Invalid token rejected

- **WHEN** the email/token pair does not match an active verification row
- **THEN** the server responds 401 with the `email token invalid` error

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

### Requirement: Canonical pubkey id hashing

The API server SHALL compute a pubkey id as
`sha256(JSON.stringify({keys:{signingKey,encryptionKey}, signature?}))` in that
canonical TypeScript property order, independent of the order of the stored
JSON. Empty pubkeys SHALL yield an empty id and non-pubkey JSON SHALL keep the
prior raw-byte fallback.

#### Scenario: Stored order does not change the id

- **WHEN** the same pubkey is stored with `signingKey` first (TS order) and with `encryptionKey` first (Go map order)
- **THEN** both hash to the same id

#### Scenario: Envkey fetch signer matches the trust chain

- **WHEN** `/fetch` returns a generated envkey whose key rows were re-serialized by Go
- **THEN** `encryptedByPubkeyId` equals the id used in the signed trust chain and trusted root, so envk-source accepts the signer
