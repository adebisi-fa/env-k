# Spec Delta

## MODIFIED Requirements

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
