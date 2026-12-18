# core-process-live-updates Specification

## Purpose

Defines how the Go core process keeps organization state live: one authenticated
server WebSocket per signed-in org account, push-triggered session refreshes,
and local UI notifications.

## Requirements

### Requirement: Authenticated org socket per signed-in account

The core process SHALL maintain at most one server WebSocket per signed-in
organization account that has a token, connecting to `wss://<hostUrl>/` with the
account's signed token auth parameters. It SHALL NOT connect for CLI-key
accounts, accounts without a token, a locked device, or an unreachable network
state.

#### Scenario: Account connects with signed token auth

- **WHEN** a signed-in org account has a token and the core starts or completes an action that adds it
- **THEN** the core opens one WebSocket to `wss://<hostUrl>/` whose `Authorization` header is the signed `tokenAuthParams` for that account

#### Scenario: Locked device connects nothing

- **WHEN** the core state is locked at startup or becomes locked
- **THEN** no org WebSocket remains open and no new connection is attempted

#### Scenario: CLI-key account is skipped

- **WHEN** the only stored account is a CLI-key account
- **THEN** no org WebSocket is opened

### Requirement: Push messages refresh the account session

When an org socket receives a message, the core SHALL debounce briefly per
account, refresh that account through the same session-refresh behavior as the
`REFRESH_SESSION` action, and then notify local UI sockets with an `update`
message carrying that account id. The notification SHALL be sent even when the
refresh fails.

#### Scenario: Message refreshes the graph

- **WHEN** the server sends an org update for a connected account
- **THEN** the core fetches a fresh session for that account and broadcasts `{"type":"update","accountId":"<id>"}` to open local UI sockets

#### Scenario: Burst is coalesced

- **WHEN** several org updates arrive for the same account within the debounce window
- **THEN** the core performs one refresh, not one per message

#### Scenario: Failed refresh still notifies

- **WHEN** the socket-triggered refresh fails
- **THEN** the local UI still receives the `update` message for that account

### Requirement: Refresh matches the HTTP session-refresh contract

A socket-triggered refresh SHALL update the same account state as the
`REFRESH_SESSION` action: the graph and session fields, orphaned encrypted
blobs, pending environment initialization, the stale-graph retry, and
last-activity timestamps. A failed refresh SHALL NOT leave the acting account
with partial graph data.

#### Scenario: Graph changes become visible

- **WHEN** another device changes the organization graph
- **THEN** after the push-triggered refresh the local account graph matches the server, including the new `graphUpdatedAt`

#### Scenario: Orphaned blobs are cleared

- **WHEN** a refreshed graph no longer references an encrypted blob held locally
- **THEN** that blob is removed from local state as part of the refresh

### Requirement: Reconnection follows the TypeScript backoff policy

The core SHALL reconnect after an unexpected close using a 5 second base delay,
preferring a 100× delay for throttled responses and unresolvable hosts, and
SHALL NOT retry after an unauthorized handshake (`4001`/401). It SHALL refresh
the account once on close, and once after a successful reconnection, except
that a non-authorization close SHALL skip the close refresh when the account
already carries a failed session refresh.

#### Scenario: Transient close reconnects

- **WHEN** the socket closes without an authorization failure
- **THEN** the core refreshes the account and retries the connection after the backoff delay

#### Scenario: Existing session error is not hammered

- **WHEN** a non-authorization close follows an account session refresh that already failed
- **THEN** the core schedules the reconnect without repeating the failed refresh

#### Scenario: Unauthorized close stops retrying

- **WHEN** the socket closes with code 4001 or the handshake returns 401
- **THEN** the core refreshes the account once and opens no further connection until a later action changes the account

#### Scenario: Throttled host backs off

- **WHEN** the handshake is rejected with 429
- **THEN** the next attempt is delayed by the throttled multiplier instead of the base delay

#### Scenario: Reconnect refreshes state

- **WHEN** a retried connection opens
- **THEN** the core refreshes that account so changes made while disconnected are applied

### Requirement: Account changes reconcile sockets

On startup and after every successful core action, the core SHALL reconcile
open sockets with stored accounts: connect newly signed-in accounts, close
signed-out or removed ones, and close everything on shutdown. Shutdown SHALL
stop reconnection attempts.

#### Scenario: Sign-in connects

- **WHEN** sign-in or registration adds a signed-in account
- **THEN** a socket for that account is opened without restarting the core

#### Scenario: Sign-out closes

- **WHEN** an account loses its token or is removed
- **THEN** its socket is closed and retries stop

#### Scenario: Shutdown stops reconnecting

- **WHEN** the core process shuts down
- **THEN** all org sockets close and no retry timer opens a new one
