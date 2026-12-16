# Design

## Context

The API server performs optimistic concurrency control on graph actions: it
compares the request's `meta.graphUpdatedAt` with the org row's current value
under `SELECT ... FOR UPDATE` and answers `400 client graph outdated` without
writing anything. `handler.ts` catches that exact error for API request
actions, waits `Math.random() * OUTDATED_GRAPH_REFRESH_MAX_JITTER_MS` (200ms),
builds a refresh action (`GET_SESSION`, or `AUTHENTICATE_CLI_KEY` for
`clientCliAuth`), and re-dispatches the root client action with
`skipWaitForSerialAction`, marking the result `retriedWithUpdatedGraph`. Bulk
builders such as `INVITE_USERS` dispatch `BULK_GRAPH_ACTION` from inside the
client action, so the retry re-runs the whole client action and rebuilds the
envelopes.

The Go core dispatches through `handleAction`'s action switch and returned the
API error unchanged.

## Goals / Non-Goals

**Goals:**
- Match the TypeScript recovery for authenticated account actions, including
  bulk actions such as `INVITE_USERS` and direct graph actions.
- Retry at most once, so a genuinely stale client still reports the conflict.
- Keep server behavior and wire formats unchanged.

**Non-Goals:**
- Change the API's concurrency check.
- Add retries for custom-auth onboarding (accept/redeem), which post with their
  own auth context and have no session/CLI key to refresh.

## Decisions

- Put the retry around the existing action switch in `handleAction` with a
  label + `goto`, so the same action code re-runs and rebuilds its API payloads
  from refreshed state, mirroring the TypeScript re-dispatch. Skip the retry
  when `lookupAuth(accountID)` is empty (onboarding flows) or when the refresh
  itself fails; in both cases the original error is returned.
- Refresh through the existing `refreshSession` and `authenticateCLIKey`
  helpers. `UPDATE_ENVS`/`REENCRYPT_ENVS` refresh with
  `skipWaitForReencryption`, as in `handler.ts`.
- Expose the jitter as a var so tests run instantly.
- Keep the wait under the existing dispatch lock; the TS core has a single
  event loop, so serializing the retry matches its semantics, and the wait only
  happens on the rare conflict.

## Risks / Trade-offs

- [A retried non-idempotent action could duplicate writes] → the server rejects
  stale actions before any write, so the first attempt has no effects; the retry
  is the first applied attempt.
- [Refreshing a session can itself mutate local state] → it is the same
  `GET_SESSION` flow a manual refresh uses, and failures keep the original
  conflict error.
