# Spec Delta

## ADDED Requirements

### Requirement: Core process unauthenticated action parity

The Go core process SHALL dispatch API actions whose TypeScript registration omits authentication without requiring an account context or token, and SHALL route them to `context.hostUrl` when supplied, else the known account's stored host, else the default API host.

#### Scenario: Email verification without account context

- **WHEN** the UI dispatches `CREATE_EMAIL_VERIFICATION` or `CHECK_EMAIL_TOKEN_VALID` with no `accountIdOrCliKey`
- **THEN** the core forwards the action unauthenticated instead of failing with `Action requires authentication.`

#### Scenario: Email verification honors context host

- **WHEN** an unauthenticated action is dispatched with a `context.hostUrl` override
- **THEN** the core posts the action to that host rather than the default cloud host

#### Scenario: Signed-out account host fallback

- **WHEN** an unauthenticated action is dispatched for an existing signed-out account without a `context.hostUrl`
- **THEN** the core posts it to the account's stored host
