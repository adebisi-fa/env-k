# Design

## Context

See `proposal.md` for motivation. The Go core is one process: `server.go` owns
the listeners, `stateStore` holds the persisted accounts and graph, `apiClient`
posts API actions, and `wsHub` pushes local-socket messages to the UI. The TS
reference (`core_process/src/org_sockets.ts`, `handlers/socket.ts`,
`refresh_sessions.ts`) runs sockets in the worker and state in the main process;
the Go port has none of that IPC.

Existing pieces to reuse: `stateStore.signedAuthParams`, `stateStore.refreshSession`
(GET_SESSION, trusted-root/device verification, env sync/init, crypto upgrade,
stale-graph retry), `stateStore.clearOrphanedBlobs`, `wsHub.broadcast`, and the
`REFRESH_SESSION` action body in `actions.go`.

## Goals / Non-Goals

**Goals:**
- Preserve TS-observable behavior: connection lifecycle, debounce, refresh,
  local update, close/open refresh, backoff multipliers, no-retry on 401/4001.
- Keep one code path for session refresh so the HTTP action and socket path
  cannot drift.
- Make the manager testable without a real server or real timers.

**Non-Goals:**
- No worker/cluster IPC; Go has one process.
- No generated-envkey sockets (those are for `envkey-source`, not the core).
- No UI or server changes; the proxy and protocol already work.
- No new auth type or protocol field.

## Decisions

**Port the TS socket client; do not poll.**
A periodic `REFRESH_SESSION` loop would be smaller, but adds constant load and
30 s latency, and still misses the server's push semantics. The server already
emits org updates and the proxy now routes them.

**Single-process manager keyed by account id.**
The TS worker/main split exists because the TS core used a cluster. In Go,
`orgSocketManager` owns `map[accountID]*conn`, retry timers, and a shutdown
flag. `resolve(skipJitter)` reads the account snapshot under `stateStore.mu`,
then does network work without holding the store lock. This is deliberately
different from TS's message types and `OrgSocketStateSlice`, with no visible
difference.

**One refresh helper for both paths.**
Extract the `actionRefreshSession` case into `refreshAccountSession(accountID,
clientID)` used by HTTP and the socket manager. It acquires `stateStore.mu`,
applies `touch`, calls `refreshSession` (which already handles GET_SESSION,
trusted-root verification, env sync/init, crypto upgrade, and stale-graph
retry), calls `clearOrphanedBlobs` on a modified response, persists, unlocks,
and broadcasts `{"type":"update","accountId"}`. The HTTP path keeps its action
diffs; the socket path sends the scoped update. This closes the existing gap
where Go's HTTP `REFRESH_SESSION` skipped orphan cleanup and last-activity
bookkeeping.

**Notifications are unconditional.**
The TS socket handler sends the local update in `finally`/`.then` even when the
refresh fails; the UI then refetches and can surface the error. Mirror that:
attempt refresh, persist/broadcast regardless, log the failure.

**Refresh triggers.**
- Message: per-account debounce of 400 ms + 0–200 ms jitter; a later message
  replaces the pending timer (TS `RECEIVED_ORG_SOCKET_MESSAGE`).
- Close and post-reconnect open: immediate refresh, except generic closes skip
  it when `fetchSessionError` is already set (TS `abortIfError`); 401/4001
  bypass that skip.
- Post-action reconciliation uses `skipJitter` so sign-in is not delayed.

**Connection policy.**
Gorilla dialer with a 5 s handshake timeout, custom `Authorization` header from
`signedAuthParams` (device accounts only), and `wss://<hostUrl>/`. Reconnect
delay is 5 s × multiplier + 0–3 s jitter; multiplier 100 for 429 and DNS
failures. Close code 4001 or handshake 401 stops retries. A 10 s ping ticker
per connection with a 70 s read deadline is equivalent to the TS 10 s ping and
9 s pong timeout; gorilla's default pong handler extends the deadline.

**Identity in refresh requests.**
`clientName: "core"`, `clientId: "core"`, `accountIdOrCliKey: <account>` matches
TS. `clientVersion` uses the running Go CLI version, not the frozen TS `2.5.0`.
The server only logs it; reporting the real binary avoids claiming a version the
process is not.

**Test seams.**
Package-level timing vars (jitter, retry base, debounce, ping interval) and an
injectable dialer/URL builder let tests use a local `httptest` WebSocket server
and assert behavior without sleeps of seconds. The existing `apiPoster` seam
covers refresh responses.

## Risks / Trade-offs

- [Store lock held during refresh network I/O can block UI actions] → Same
  serialization the HTTP action already has; keep the debounce short and never
  hold the manager lock while dialing or refreshing.
- [Duplicate refresh from message + close of the same connection] → TS also
  refreshes on both paths; the per-account debounce coalesces bursts, and the
  close refresh is skipped when a recent message refresh is pending.
- [Reconnect storm after server restart] → Base 5 s plus jitter and the 100×
  multiplier for 429/DNS; no retry after auth failures.
- [Refresh failure leaves the UI stale] → The unconditional update forces a
  refetch; errors are logged and stored by the existing session error fields.
- [Account token changes while connected] → Do not reconnect on token change;
  TS keeps the socket, and the next refresh/close decision uses current state.
  Sign-out removes the token and reconciliation closes the socket.

## Migration Plan

No data migration. The feature starts with the core process. Rollback is the
previous core binary; no schema or persisted-state format changes. Verify with
the local test server and, in a deployment, a 101 handshake plus one
socket-triggered refresh log line.
