# Spec Delta

## ADDED Requirements

### Requirement: Core process stale-graph recovery

The Go core process SHALL recover from the API's `400 client graph outdated`
rejection for authenticated account actions the way the TypeScript core does:
wait up to 200ms of jitter, refresh the account session (`GET_SESSION`) or
re-authenticate a CLI key, then re-dispatch the action once. It SHALL NOT
recover custom-auth onboarding flows that have no session to refresh, and SHALL
surface the original conflict if the refresh fails or the retry conflicts again.

#### Scenario: Pending invitation regeneration after a concurrent change

- **WHEN** an `INVITE_USERS` dispatch receives `400 client graph outdated`
- **THEN** the core refreshes the session and re-dispatches the invitations once with the refreshed `graphUpdatedAt`, returning success

#### Scenario: CLI-key account refresh

- **WHEN** a CLI-key-authenticated action receives `400 client graph outdated`
- **THEN** the core re-authenticates that key and retries the action once

#### Scenario: Retry still conflicts

- **WHEN** the retried dispatch also receives `400 client graph outdated`
- **THEN** the core returns that conflict without a third attempt

#### Scenario: Onboarding flow

- **WHEN** an invite, device-grant, or recovery accept action conflicts
- **THEN** the core returns the original error without attempting a session refresh
