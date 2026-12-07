# Design

## Context

The community API server is a single Node entry point (`public/app/api/runtimes/express/src/main_api_community.ts`) built by webpack to one bundle run under `node` — no pkg/SEA. `handler.ts` (2,260 lines) dispatches `POST /action` to 76 registered handlers (of 149 enum action types; the other 66 are cloud-only and unregistered in this fork, so they 404). The server is **zero-knowledge**: its entire crypto surface is Ed25519 `sign.detached.verify` / `sign.open`, sha256 pointer hashes, and base58 tokens — it stores opaque `encryptedKey`/`encryptedEnv` blobs it never decrypts. Persistence is MySQL with an EAV `objects` table (knex runs migrations only; runtime is hand-written SQL in `db.ts`/`db_fns.ts`). The coupling center is `core/lib/graph` (~6k lines of authz/permissions/current-key logic) plus `blob/blob_keys.ts` (1,768 lines) — every graph action routes through them. Total: ~19k server TS lines plus a ~15k server-reachable slice of `core/`.

Two assets de-risk the port: the wire-protocol spike (byte-for-byte Go replay + deterministic capture proven), and the existing jest e2e suite (~12k lines) that drives the server black-box over HTTPS via `DOMAIN` — it can be pointed at the Go server unchanged as the behavioral gate. See proposal.md for motivation.

## Goals / Non-Goals

**Goals:**
- Byte-compatible transport (bodies, status, error shapes) and correct crypto semantics (auth), proven per cluster, not by eye.
- Incremental cluster-by-cluster port; each cluster's parity gate passes before the next begins, so partial progress is always mergeable and the TS server keeps serving until cutover.
- One static Go binary per platform, same env-var config, operating on the existing MySQL schema and data in place.
- Reuse cli-go's interop-tested Go crypto and the `scripts/parity*` fixture pattern.

**Non-Goals:**
- Any client-visible protocol change or new feature — the wire format is frozen.
- Cloud-only actions (external auth/SAML/OAuth, SCIM, groups, billing, Vanta, org stats) — they stay unregistered and 404.
- Rewriting the TS client `core` or the React UI; browser-access hardening and web-UI hosting are separate changes (`web-access-core`, `remove-desktop-web-ui`).
- Data migration or schema redesign — the EAV store is reproduced, not replaced.

## Decisions

1. **Module + crypto.** New module `public/app/server-go`. Server crypto is stdlib (`crypto/ed25519`, `crypto/sha256`) plus base58 (the same lib envkey-source already uses); it needs only *verify*, not the client's box/secretbox, so it does not couple to cli-go's crypto package. Reuse cli-go's interop fixtures to prove signature-format parity. Alternative considered: share one crypto module with cli-go — rejected, the server surface is a strict subset and stdlib is smaller.

2. **Two-layer parity gate.** (a) `scripts/parity-server` golden HTTP fixtures replayed with an **order-insensitive JSON comparator** plus exact status / raw-text / error-shape checks — the transport gate. (b) the existing jest e2e suite pointed at the Go server via `DOMAIN` — the primary behavioral gate per cluster. Rationale: the spike's byte-exact echo proves the *method*, but a real server computes responses, so the gate for computed bodies is order-insensitive JSON equality (clients parse JSON, they don't diff bytes); byte-exact is reserved for raw-text and error fixtures.

3. **JSON key ordering.** Emit response bodies from typed structs whose field declaration order matches the TS serialization order (Go marshals struct fields in declaration order), with `json.RawMessage` passthrough for opaque blobs and an ordered-map helper for dynamic graph objects. The order-insensitive comparator means clients are unaffected regardless; this resolves spike finding #2 without a full ordered-JSON runtime.

4. **Persistence.** Reuse the existing MySQL schema and SQL migrations unchanged; the Go server reads/writes the same `objects` EAV rows and reproduces the graph-key scheme (`graph_key.ts`) and the object-transaction statement compiler (`objectTransactionStatements`) verbatim. `database/sql` + `go-sql-driver/mysql`. knex stays the migration tool for now (the Go server runs the same migrate step). Alternative: a Go migration runner — deferred to keep C0 small.

5. **Graph/authz port first-class.** `core/lib/graph` is the highest-risk port and every authorizer depends on it, so it is ported as its own package with unit-level parity against TS *before* the first graph-action cluster (org/users) ships.

6. **Cluster order by dependency:** foundation → crypto/trust → auth+sessions+email → graph+org/users/rbac → apps+blocks → envs+encrypted-key machinery → envkey fetch hot path → invites/device-grants/recovery → devices+cli-users → logs → WebSocket (last, since it needs the socket-update metadata every handler produces). Unregistered cloud-only actions stay unregistered → automatic 404 parity.

7. **Optimistic concurrency.** Reproduce `graphUpdatedAt` + `SELECT … FOR UPDATE` org re-read at REPEATABLE READ; the losing concurrent write returns the same 400 "client graph outdated" with no partial commit.

8. **Distribution.** `CGO_ENABLED=0` cross-compile (win/mac-x64/mac-arm64/linux) signed with the fork minisign keypair (same as cli-go). Deploy serves the static binary with a signature check; the webpack bundle is retired from the shipped artifact; the TS server stays in-repo as the oracle.

## Risks / Trade-offs

- **Graph/authz port correctness** → per-authorizer unit parity fixtures + the cluster's full e2e subset must pass before merge.
- **Encrypted-key diff/reorder in envs + fetch clusters** → golden encrypted-key fixtures + byte-parity of `fetchResult` (SDK-consumed). Upstream itself disabled reencryption on this path (`handler.ts:1420-1436`) — mirror it exactly, do not "fix" it.
- **JSON key ordering** → order-insensitive gate + ordered structs; byte-exact only where clients depend on raw bytes.
- **Optimistic-lock race semantics** → a concurrency test asserting 400 on a stale write and no partial commit.
- **e2e suite coupling to TS internals** → it is black-box over HTTPS; if any test pokes TS-only internals, mark it and re-home that assertion to a fixture.
- **Duration (months)** → clusters merge incrementally behind the gate; the TS server keeps serving until cutover, so there is no big-bang risk.
- **MySQL-only** → the port targets MySQL (`mysql2` → `go-sql-driver/mysql`); Postgres is out of scope for this fork.

## Migration Plan

- Develop the Go server alongside the TS server in dev/CI; point the e2e suite at the Go server per cluster as each passes.
- Cutover: release CI produces the Go binary; deploy swaps bundle → binary behind a signature check. Because the protocol is byte-identical, rollback is a binary swap with no data to reverse.
- The TS server remains in-repo as the parity oracle but is no longer built into the shipped artifact.

## Open Questions

- Migration runner: keep knex (shell out) vs a Go SQL runner — default is knex-reuse; revisit if it complicates the static-binary story.
- Ordered-map library for dynamic graph objects (hand-rolled vs an existing dep) — decide at the first graph-body cluster.
- Whether the Go WS server keeps the separate `SOCKET_PORT` topology or unifies with the HTTP port — decide at the WebSocket cluster.
