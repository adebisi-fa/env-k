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
