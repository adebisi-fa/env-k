# Spec Delta

## Purpose

Hardens the core process's token-auth mode for real browser access: only an
allowlisted web origin can reach a paired core, DNS-rebinding is blocked,
browser preflight works, brute-force token guessing is rate-limited, and the
pairing token can be rotated.

## MODIFIED Requirements

### Requirement: Configurable auth mode
The core process SHALL select its request-authentication mode from startup
configuration, supporting `ua` (User-Agent token, default) and `token`
(bearer token on HTTP requests and WebSocket handshakes). In `token` mode
the core SHALL additionally enforce browser-origin protections on every
authenticated route.

#### Scenario: Default is UA parity
- **WHEN** the core process starts without an auth-mode setting
- **THEN** it accepts the 2.5.0 `EnvKey-Client|envk|<token>` User-Agent contract and rejects requests without a valid token, matching the parity fixtures

#### Scenario: Token mode rejects missing credentials
- **WHEN** the core process starts in token mode and a request arrives without a valid bearer token
- **THEN** it responds 401 and executes no action

#### Scenario: Token mode accepts bearer credentials
- **WHEN** the core process starts in token mode and a request carries the valid bearer token
- **THEN** it serves the request exactly as the equivalent UA-authenticated request

#### Scenario: Origin allowlist
- **WHEN** a token-mode request arrives with an `Origin` not in `ENVK_CORE_ALLOWED_ORIGINS`
- **THEN** the core responds 403 before any route handler runs, and a request with no `Origin` header is likewise rejected

#### Scenario: Host check blocks DNS rebinding
- **WHEN** a token-mode request's `Host` header is not `localhost`, `127.0.0.1`, or a configured origin host
- **THEN** the core responds 403

#### Scenario: CORS and Private Network Access
- **WHEN** a preflight `OPTIONS` from an allowlisted origin requests the `Authorization` header or carries `Access-Control-Request-Private-Network`
- **THEN** the core answers with the matching `Access-Control-Allow-*` headers including `Access-Control-Allow-Private-Network: true`, and never with credentials-enabled wildcards

#### Scenario: Token guessing is rate-limited
- **WHEN** more than 10 requests with invalid tokens arrive within a minute on one listener
- **THEN** subsequent unauthenticated requests receive 429 with a `Retry-After` header until the window resets

## ADDED Requirements

### Requirement: Pairing token rotation
The CLI SHALL provide `envk core rotate-token` to replace the keyring-backed pairing token with a fresh random one, invalidating the previous token immediately.

#### Scenario: Rotate invalidates the old token
- **WHEN** `envk core rotate-token` completes and a request presents the old token
- **THEN** the request is rejected 401 and the newly printed token authenticates
