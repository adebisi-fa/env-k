# core-process-browser-access Specification

## Purpose

Defines the local core-process access model a browser-hosted UI needs: a configurable authentication mode, loopback-only listeners, authenticated shutdown, and the local support routes that replace desktop-shell IPC.

## Requirements

### Requirement: Configurable auth mode
The core process SHALL select its request-authentication mode from startup
configuration, defaulting to `token` and supporting `ua` (the 2.5.0
User-Agent token contract used by the desktop shell). In `token` mode the core
SHALL accept `Authorization: Bearer` on HTTP requests and the pairing token on
WebSocket handshakes, SHALL accept the local `EnvKey-Client` User-Agent token
(browsers cannot set `User-Agent`), and SHALL enforce browser-origin
protections on browser requests.

#### Scenario: Default mode is token
- **WHEN** the core process starts without an auth-mode setting
- **THEN** it serves browser requests only with a valid bearer token from an
  allowlisted origin, while still accepting the local CLI/desktop User-Agent
  token

#### Scenario: Default is UA parity
- **WHEN** the core process starts with `ua` (the desktop/legacy setting)
- **THEN** it accepts the 2.5.0 `EnvKey-Client|envk|<token>` User-Agent
  contract and rejects requests without a valid token, matching the parity
  fixtures

#### Scenario: Local CLI credential in token mode
- **WHEN** a token-mode request carries a valid `EnvKey-Client` User-Agent
  and no `Origin`
- **THEN** it is served, because a browser cannot set `User-Agent`

#### Scenario: Token mode rejects missing credentials
- **WHEN** the core process starts in token mode and a browser request
  arrives without a valid bearer token
- **THEN** it responds 401 and executes no action

#### Scenario: Token mode accepts bearer credentials
- **WHEN** the core process starts in token mode and a request carries the
  valid bearer token
- **THEN** it serves the request exactly as the equivalent UA-authenticated
  request

#### Scenario: Origin allowlist
- **WHEN** a token-mode request arrives with an `Origin` not in
  `ENVK_CORE_ALLOWED_ORIGINS`
- **THEN** the core responds 403 before any route handler runs, and a request
  with no `Origin` header is likewise rejected unless it carries a valid local
  User-Agent token

#### Scenario: Host check blocks DNS rebinding
- **WHEN** a token-mode request's `Host` header is not `localhost`,
  `127.0.0.1`, or a configured origin host
- **THEN** the core responds 403

#### Scenario: CORS and Private Network Access
- **WHEN** a preflight `OPTIONS` from an allowlisted origin requests the
  `Authorization` header or carries `Access-Control-Request-Private-Network`
- **THEN** the core answers with the matching `Access-Control-Allow-*` headers
  including `Access-Control-Allow-Private-Network: true`, and never with
  credentials-enabled wildcards

#### Scenario: Token guessing is rate-limited
- **WHEN** more than 10 requests with invalid tokens arrive within a minute on
  one listener
- **THEN** subsequent unauthenticated requests receive 429 with a
  `Retry-After` header until the window resets

### Requirement: Loopback-only listeners
The core process SHALL bind its HTTP and WebSocket listeners to loopback addresses only.

#### Scenario: Off-host connection refused
- **WHEN** a host on the LAN attempts to connect to a core-process port
- **THEN** the connection is refused because no listener is bound to a non-loopback address

### Requirement: Authenticated shutdown in token mode
In token mode the core process SHALL require a valid token for every route except the liveness route `/alive`.

#### Scenario: Unauthenticated stop refused
- **WHEN** `GET /stop` is called in token mode without a valid token
- **THEN** the core process responds 401 and keeps running

### Requirement: Local UI support routes
The core process SHALL expose local routes for UI log forwarding and error reporting, replacing the desktop shell's IPC bridge for a browser-hosted UI.

#### Scenario: Log batch accepted
- **WHEN** an authenticated client posts a batch of log entries
- **THEN** the entries are appended to the desktop log file

#### Scenario: Error report triggered
- **WHEN** an authenticated client requests an error report with a message
- **THEN** the core process runs the installed CLI's error-report command with that message

#### Scenario: Unauthenticated support request refused
- **WHEN** a token-mode client posts to `/log` or `/report-error` without a valid token
- **THEN** the core process responds 401, writes no log entry, and starts no error-report process

### Requirement: Pairing token rotation
The CLI SHALL provide `envk core rotate-token` to replace the keyring-backed pairing token with a fresh random one, invalidating the previous token immediately.

#### Scenario: Rotate invalidates the old token
- **WHEN** `envk core rotate-token` completes and a request presents the old token
- **THEN** the request is rejected 401 and the newly printed token authenticates
