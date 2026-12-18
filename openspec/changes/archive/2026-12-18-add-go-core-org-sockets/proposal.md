# Proposal

## Why

The Go core process never connects to the server's organization WebSocket. The
TypeScript core did (`core_process/src/org_sockets.ts`), so the UI and CLI see
changes made by other users or devices only after a manual refetch. The server
side is now reachable: the CapRover proxy forwards upgrades on the public host
to the socket listener. The remaining gap is in the core.

## What Changes

- Add a remote org-socket client to the Go core: one authenticated WebSocket per
  signed-in org account, at `wss://<hostUrl>/`, using the account's signed token
  auth params.
- On any socket message, debounce briefly, refresh that account's session
  through the same semantics as `REFRESH_SESSION`, and notify open local UIs
  with `{"type":"update","accountId":...}`.
- Reconnect with the TS behavior: 5 s base backoff, 100× for throttled or
  unresolvable hosts, no retry on 4001/401, refresh on close and after
  reconnection.
- Add the TS `REFRESH_SESSION` steps the Go core currently omits from both the
  HTTP action and the socket path: orphaned-blob cleanup and last-activity
  bookkeeping. Keep the existing stale-graph retry and environment
  initialization.
- Reconcile sockets after every successful core action and on startup: connect
  new accounts, close signed-out or locked ones, and stop when the device is
  locked.
- Cover the behavior with a local test WebSocket server: auth header, refresh,
  local update, no-retry, reconnect, sign-out, lock, and shutdown.

## Capabilities

### New Capabilities

- `core-process-live-updates`: how the Go core process maintains organization
  WebSocket connections and turns push messages into refreshed local state and
  UI notifications.

### Modified Capabilities

None. No existing requirement text changes; the socket feature is a new
capability, and the `REFRESH_SESSION` additions restore behavior already
specified for the TS core.

## Impact

- New `public/app/client/cli/internal/coreproc/server/orgsockets.go` and tests.
- `server.go`: socket manager lifecycle.
- `actions.go`: post-action reconciliation and a shared session-refresh helper.
- `ws.go`: scoped local update broadcast.
- No server, protocol, schema, UI, or release changes.
