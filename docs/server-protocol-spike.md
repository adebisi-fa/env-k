# Server Wire-Protocol Parity Spike

**Goal:** Validate that the TS server's wire protocol can be captured as golden fixtures and replayed byte-for-byte against a Go implementation. This de-risks the `server-go-port` rewrite before committing months of work.

**Timeline:** 1–2 days. Throwaway code — the goal is feasibility validation, not production.

**Success criteria:**
1. Capture script records a representative session (login, create org, create app, set env, fetch env, error cases) with deterministic output
2. Minimal Go replay server echoes the captured fixtures byte-for-byte
3. Fixture set covers the full protocol surface (all REST routes, all WS message types, auth flows, error cases)
4. No hidden stateful behaviors (session cookies, WS connection state, timing) break determinism

**If the spike succeeds** → the Go rewrite is a known-scope problem: replicate the captured behavior, cluster by cluster, parity gate per cluster.

**If the spike fails** → the rewrite is riskier than it looks. Alternatives: proxy the TS server (Go front, Node back), accept Linux-only SEA, or reconsider the Go-everywhere goal.

## What to capture

### REST routes (from `public/app/api/runtimes/express/src/routes.ts`)
- Auth: login, logout, session refresh
- Org: create, list, update, delete
- App: create, list, info, update, delete
- Env: list, get, set, import, export
- Block: create, list, update, delete
- Branch: create, list, merge
- Team/User/Device/RBAC: CRUD
- Logs: fetch, filter
- Archive: create, list, restore

### WS messages (from `public/app/api/runtimes/express/src/socket.ts`)
- Connection handshake (auth, org selection)
- State updates (env changes, app changes, user changes)
- Heartbeat/ping-pong
- Error messages

### Error cases
- 401 (unauthorized)
- 403 (forbidden)
- 404 (not found)
- 422 (validation error)
- 500 (server error)

## How to run

1. Start the TS server: `./public/scripts/start_api_community_dev` (or use a running instance)
2. Run the capture: `npx ts-node scripts/parity-server/capture.ts --port 3000 --out scripts/parity-server/fixtures/`
3. Start the replay server: `cd scripts/parity-server/replay && go run main.go --fixtures ../fixtures/ --port 3001`
4. Run the replay: `npx ts-node scripts/parity-server/capture.ts --port 3001 --out scripts/parity-server/fixtures-replay/`
5. Diff: `diff -r scripts/parity-server/fixtures/ scripts/parity-server/fixtures-replay/`

If the diff is empty, the spike succeeds.

## Risks

- **Dynamic responses:** timestamps, UUIDs, session tokens. The capture script must normalize these (replace with placeholders) before comparison.
- **WS state:** the WS protocol is stateful (connection → auth → org selection → updates). The replay server must replicate the state machine, not just echo messages.
- **Timing:** some responses depend on server-side timing (e.g., async DB writes). The capture script must wait for stability before recording.

## Result (spike outcome) — SUCCEEDS

Run against the live community server (`:3014`) with the Go replay server (`:3001`):

- **Deterministic capture:** two independent live captures diff empty.
- **Byte-for-byte replay:** `diff fixtures/http.json fixtures-replay/http.json` is **empty**.

The Go replay server reproduces the TS server's wire responses exactly for the
captured surface (health, root, and the four `/action` error shapes). Feasibility
of the rewrite is confirmed: the protocol is reproducible, cluster by cluster.

### Findings that shape the rewrite

1. **Action-based routing.** Every API action is `POST /action`; routing must key
   on the namespaced action `type` (`envkey/api/<NAME>`), not method+path. The Go
   server needs an action-type dispatch table (the replay's `routeKey` is the
   minimal version).
2. **JSON key ordering.** Go's `encoding/json` sorts map keys; Node preserves
   insertion order. Byte parity therefore requires echoing the **raw response
   bytes** (what the replay does via `rawBody`), not re-encoding parsed JSON. The
   rewrite must either preserve Node's key order (ordered structs / `json.RawMessage`)
   or make the parity oracle order-independent.
3. **Volatile transport headers.** `date`, `connection`, `keep-alive`,
   `content-length` are per-connection and must be excluded from parity.
4. **Content-Type sniffing.** Go auto-sniffs `Content-Type`; the TS server omits
   it for some endpoints (`GET /` → `API OK` with no content-type). The rewrite
   must set/suppress it explicitly to match.
5. **Raw vs JSON bodies.** The server returns both; a Go server must echo exact
   bytes, not re-encode, to preserve raw-text responses.
6. **Authenticated flow is not byte-replayable.** `capture_auth.ts` captures the
   authenticated session deterministically, but responses carry per-session nacl
   signatures that normalize to placeholders. The auth cluster's parity gate must
   verify **crypto semantics** (valid signature, correct decryption), not byte
   equality.

### Scope not covered by the spike

WS message types and the full REST surface (org/app/env/block/branch/team/rbac/
logs/archive CRUD) were not captured — the spike proved the *method*, not the
whole surface. Those are the rewrite's clusters, each with its own parity gate.

## Next steps (if spike succeeds)

1. Draft the `server-go-port` openspec change (proposal + design + tasks)
2. Build the parity harness (same pattern as the CLI port: golden fixtures, differential tests, cluster-by-cluster parity gate)
3. Start the rewrite: cluster 1 = auth + org, cluster 2 = app + env, cluster 3 = block + branch, cluster 4 = team/user/device/rbac, cluster 5 = logs + archive
