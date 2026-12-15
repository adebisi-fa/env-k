# Design

## Context

See `proposal.md`. The Go core ports `core_process` handlers and must match the frozen TypeScript behavior, including keys-only responses from servers >= 2.2.0 and TS trust checks during env/changeset decryption.

## Goals / Non-Goals

**Goals:**
- Match TS keys-only loading, keyable verification, graph-action env prefetch, and changeset timestamp behavior.
- Keep incompatible responses fail-closed without leaving trust/graph state behind.

**Non-Goals:**
- Change server wire formats; the Go server already matches TS keys-only responses.
- Change deliberate fork behavior outside these env decrypt/fetch parity paths.

## Decisions

- Verify `encryptedById` through the account graph/trustedRoot before decrypting envs/changesets; LOAD_* install response graph/root first and restore/clear on failure.
- Reuse `fetchRequiredEnvs` semantics in one shared helper: request only stale required envs/changesets and set `keysOnly` for graph-action prepasses.
- Drive empty/replace `changesetsFetchedAt` only from parents whose changesets were actually updated, matching `decryptedEnvsStateProducer`.

## Risks / Trade-offs

- [LOAD_* temporarily installs graph before decrypt] -> Snapshot/rollback in invite/device-grant loads, trust-state clear in recovery load; covered by tests.
- [Timestamp-based fetch may trigger extra refetch when old fixtures lack timestamps] -> Matches TS behavior; covered by server test suite.
