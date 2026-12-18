# Tasks

## 1. Shared refresh path

- [x] 1.1 Add `wsHub.broadcastUpdate(accountID)` emitting `{"type":"update","accountId":...}` and verify it with a local WebSocket test that only the matching account message is asserted
- [x] 1.2 Extract the `actionRefreshSession` body into `refreshAccountSession(accountID, clientID)`, adding `touch`, `clearOrphanedBlobs` on a modified session, and persistence, and verify the existing `REFRESH_SESSION` tests still pass plus a new test that an orphaned encrypted blob is removed
- [x] 1.3 Keep the HTTP `REFRESH_SESSION` response diffs intact while using the shared helper and verify the recorded action response shape is unchanged

## 2. Org socket manager

- [x] 2.1 Implement `orgsockets.go`: account auth params, `wss://<hostUrl>/` dial, one connection per token-bearing org account, nothing for CLI-key accounts, and verify with a local `httptest` WebSocket server that the `Authorization` header is the signed `tokenAuthParams`
- [x] 2.2 Implement message handling: per-account 400 ms + 0–200 ms debounce, `refreshAccountSession`, and unconditional scoped `update`; verify a message triggers one refresh and one local update, a burst coalesces, and a failed refresh still sends the update
- [x] 2.3 Implement ping/pong (10 s ping, 70 s read deadline) and reconnection: 5 s base + jitter, 100× for 429/DNS, no retry on 4001/401, refresh on close and after reconnect; verify each case with shortened test timings
- [x] 2.4 Implement `resolve` lifecycle: startup connect, post-successful-action reconcile, locked/network-unreachable close, signed-out/removed close, and shutdown with no retries; verify sign-in connects, sign-out closes, lock closes, and shutdown stops reconnects
- [x] 2.5 Wire the manager into `server.go` (`New`, `Start`, `Shutdown`) and call `resolve(true)` after successful actions in `actions.go` outside the state lock; verify with `go test -race ./internal/coreproc/server`
- [x] 2.6 Update the `ws.go` live-source comment and add a short "Live updates" note to `docs-site/src/content/docs/reference/core.mdx`; verify the documented behavior matches the tests and `npm --prefix docs-site run build` still passes

## 3. Verification

- [x] 3.1 Run `go test ./...` and `go vet ./...` in `public/app/client/cli` and verify both pass
- [x] 3.2 Cross-compile `envk-server`-free core paths for linux/amd64, darwin/amd64, darwin/arm64, and windows/amd64 with `go build` and verify no platform-specific build failures
- [x] 3.3 Run the org-socket test suite against a local WebSocket server with `-race` and verify no data races or leaked goroutines

## Workflow follow-up

- Review the change against `openspec/specs/core-process-live-updates/spec.md` before archiving.
- Archive the change after review; no schema or persisted-state migration is needed.
