# Core-contract audit — 2026-12-22

Scope: the TS↔Go contract around the core process (`/state`, `/action`, WS,
on-disk state, crypto payloads) and the harness that checks it.

Method: three independent reviews (action/route inventory, harness oracle,
Go parity seams), then spot-checks against the code. Findings below are marked
**verified** when reproduced or read directly.

## Confirmed High

### 1. Action state diffs are not compared (verified)

`normalize.js` drops every `diffs` array unless the same object has a `reverse`
sibling. `/action` returns the authoritative state patch at `result.body.diffs`;
none survive normalization. Current `ts.norm.json` has **0** `diffs` arrays.
A core where commits are no-ops can still pass most scenarios.

Fix: keep `result.body.diffs`, normalize volatile path segments, and assert on
values/ops. Do not drop it just because it is called `diffs`.

### 2. Stale API captures and conditional comparison (verified)

`run.sh` decrypts with `2>/dev/null || true`, does not delete old
`ts-api.json`/`go-api.json`, and skips API comparison when either is missing or
empty. A crashed decrypt can compare two stale files, or skip entirely.

Fix: delete captures before decrypt, fail on decrypt error, compare
unconditionally, and treat `{"requests":[]}` as a failure for write scenarios.

### 3. Recorder corrupts the proxy config on interruption (verified)

`record_setup` backs up the site config after an earlier interrupted run may
already have injected `access_log ... contract_body`. `record_cleanup` removes
the format file but leaves the `access_log` line. `nginx -t` currently fails
with `unknown log format "contract_body"`.

Fix: remove any existing `contract-record.log` / `contract_body` lines before
backup and during cleanup; never restore an injected config.

### 4. Outdated-graph retry re-posts stale ciphertext (verified in code)

`outdated.go` refreshes the session, then re-posts the same `keys`/`blobs`
payload. TS fetches the outdated envs, runs `hasPendingConflicts`, and
re-dispatches the whole root action (`handler.ts:610-666`).

Consequences: a concurrent commit can be overwritten on retry, and devices
added by the refreshed graph never receive a key share.

Fix: on `client graph outdated`, rebuild the envelope from refreshed state and
honour pending conflicts instead of re-posting the old body.

### 5. Queued re-encryption and revocation requests are never processed (verified)

TS after every successful API action dispatches `REENCRYPT_PERMITTED_LOOP` for
envs with `reencryptionRequiredAt`, otherwise `processRevocationRequestsIfNeeded`
(`handler.ts:1214-1256`). Go only clears orphan blobs and root replacements.
After `REVOKE_DEVICE` / `REMOVE_APP_ACCESS` / `DELETE_GROUP_MEMBERSHIP`, the
revoked key keeps readable blobs until a manual `REENCRYPT_ENVS`.

Fix: port both post-success paths, including the `isReencrypting` guard.

### 6. No post-success trust verification (verified in code)

TS verifies the acting keyable after every success and fails with
`Updated graph broke current user's trust chain` (`handler.ts:1186-1205`).
Go has no equivalent; `verifyOrgKeyable` only runs in session/keywrap flows.
Combined with `distributeEnvPartKeys` wrapping for devices read from the graph
without verifying those recipients, key material can go to an unverified key.

Fix: verify the actor after each success and every target keyable before
wrapping.

### 7. `/v1-upgrade-status` is a permanent stub (verified)

Go always returns `{}` with no auth (`server.go:370`). TS returns
`upgradeStatus` and, when finished, `inviteTokensById` behind a signed
authorization header (`server.ts:304-360`). v1 upgrade callers never see
completion tokens.

### 8. Lock does not notify WebSocket clients (verified)

`LOCK_DEVICE` returns `lockedSnapshot` but never broadcasts the TS
`{type:"update", accountId:undefined}` message (`server.ts:866`). An open UI
keeps rendering unlocked secrets.

### 9. `FETCH_ENVS` merges without clearing, and marks empty parents fetched (verified in code)

TS deletes the parent's local envs/changesets before merging
(`handlers/envs.ts:916-961`). Go only merges, so deleted environments linger.
Go also stamps `envsFetchedAt` for every requested parent, including parents
that returned nothing (`envs.go:420-428`), so later fetches no-op.

## Confirmed Medium

- Whole-value ID aliasing collapses composites: a locals id
  `app|user` becomes one `<id:N>`, hiding separator or id differences.
  Alias exact UUIDs only; split composites.
- Undecryptable blobs are silently omitted; there is no `opaqueBlobs`.
  Candidate keys come from final state, so keys rotated later cannot open
  earlier commits.
- `rotation.json` does not assert the env key or ciphertext changed; a no-op
  `REENCRYPT_ENVS` passes.
- `block-connect.json` only asserts presence; disconnect no-op and wrong
  `orderIndex` pass.
- Scenario runner stops at the first failure, hiding later divergences.
- Inventory scans action strings only. Routes and WS types are not inventoried.
  Tier 1 exercises **9 of ~150 dispatchable actions**; all API mutations are
  untested.
- `RUN`/`normalize` large-number rule maps any >1e12 number to `<timestamp>`;
  numeric env values can be hidden.
- `run.sh` rebuilds the TS oracle only when build files are missing, so TS
  edits can leave a stale oracle.
- `run.sh` starts Go after `pkill` without confirming the old port is free; a
  stale core can answer the readiness check.

## Corrected / not sustained

- “Group delete/reorder actions return 501” is not accurate: those API actions
  are in `recordedActionSubset` and reach the default proxy. They remain
  untested, not necessarily unimplemented.
- Routes and WS types are not missing: all six TS routes and three WS types
  exist in Go. They are only outside the inventory/diff.
- `/fetch` belongs to the separate `envkey-source` service, not the core.

## Recommended order

1. Harness trust first: state diffs, stale captures, recorder cleanup,
   opaque blobs, key/composite aliasing. Without these, PASS is weak evidence.
2. Core retry/rotation: outdated retry conflict gate + envelope rebuild,
   `REENCRYPT_PERMITTED_LOOP`, revocation processing, post-success trust check.
3. Fetch/state hygiene: clear-before-merge, `envsFetchedAt` only for parents
   that returned data.
4. Route/WS parity: `/v1-upgrade-status`, lock broadcast, then WS comparison in
   the harness.
5. New scenarios: API mutations (create/delete env, RBAC env role, group
   membership), revoke device, upgrade status, lock/unlock.
## Status: harness trust batch landed

- Focused env state is now compared per scenario (`focusEnvIds`), with
  generated graph objects, changesets, and key bytes excluded.
- State patches are still not diffed directly; the resolved env state is the
  contract. Changeset payload diffs are compared.
- Stale API captures are deleted, decrypt failures fail the run, and captures
  are compared unconditionally.
- Recorder setup/cleanup removes injected `contract_body` lines.
- Undecryptable blobs are reported as `opaqueBlobs`.
- Ids use stable hashes; context-derived step payload ids are scrubbed.
- Scenarios continue after a failure; Go startup waits for a free port and a
  live `/alive`.

## Status: post-success batch landed

- Successful API actions verify the acting keyable against the trusted root and
  fail with `Updated graph broke current user's trust chain` when it no longer
  verifies.
- Environments/locals flagged with `reencryptionRequiredAt` are rotated after a
  successful graph action (owner/admin only), with a guard against reentrant
  `REENCRYPT_ENVS`.
- Empty env entries now distinguish optimized-empty (`key == ""`, legitimate)
  from keys-only fetched data (`key != ""`, requires backfill).

Still open from this audit: outdated-graph conflict gate with action rebuild,
`processRevocationRequestsIfNeeded`, and FETCH_ENVS clear-before-merge for
deleted environments.

## Status: commit outdated-graph retry landed

`COMMIT_ENVS` no longer re-posts stale ciphertext. On `client graph outdated`
it refreshes the session, refetches the pending parents' envs and changesets,
checks pending conflicts against the refreshed base, and rebuilds the envelope
for one retry. Direct API `UPDATE_ENVS` calls keep the call-boundary retry used
by TS when there is no root client action.

Still open: `processRevocationRequestsIfNeeded` and safe clear-before-merge.

## Status: revocation requests and fetch clearing landed

- `PROCESS_REVOCATION_REQUESTS` now exists as a client action. It maps
  `pubkeyRevocationRequest` rows to targets, signs every keyable under each
  revoked key, re-anchors `trustedRoot` and signs it for root replacement, and
  posts `REVOKE_TRUSTED_PUBKEYS` through the graph proxy.
- After a successful graph action with no queued rotation, revocation requests
  are processed automatically.
- `FETCH_ENVS` clears every cached part of an environment the response returns
  before merging, so parts omitted by the server (revoked meta/inherits) do not
  survive. Environments absent from a partial/keys-only response keep their
  cache.

## Status: route/WS parity landed

- `/v1-alive` and `/v1-upgrade-status` are served on the main app like TS;
  upgrade status returns/clears status and gates invite tokens behind the
  signed 24h authorization.
- `LOCK_DEVICE` broadcasts a WS update.
- The harness captures WS frames and compares them, dropping documented
  progress frames and timing-dependent account-scoped org-socket updates.
- Socket final-diff pushes now follow TS: CLI/v1 clients and every async
  client/API action. `REFRESH_SESSION` is classified as a sync client action.
- Inventory now extracts routes and WS types; missing routes/WS types fail the
  gate (`routes: ts=6 go=8 missing=0`, `ws: ts=5 go=3 missing=0`).

## Status: create/delete environment scenario landed

The `environment-create` scenario exposed three Go gaps:

- `RBAC_CREATE_ENVIRONMENT_ROLE` was missing from the API dispatch table, so
  the API logging layer rejected the action with `action type not handled`.
- `CREATE_ENVIRONMENT` had no success handler; TS initializes the new env's
  keys with an `initEnvs` commit. Go now finds the created env by payload
  parent + role and commits it.
- Initializing an empty environment skipped the changeset key entirely. It now
  generates one, so device key shares match TS.

The harness also canonicalizes key paths for environments absent from final
state, since created/deleted env ids are generated per core.

## Status: RBAC environment-role update landed

- Added `RBAC_UPDATE_ENVIRONMENT_ROLE` and `CREATE_GROUP_MEMBERSHIP` API
  dispatch metadata (the update action was rejected by API logging without it).
- `z-rbac-environment-role` creates and renames a role, then asserts the graph.
- Group membership could not become a scenario: the community API registers no
  handler for `CREATE_GROUP`, so both cores legitimately fail that action.
- The harness now aligns blobs that only one side can decrypt (key absent from
  final state) and unions their opaque paths, so decrypt-coverage gaps do not
  masquerade as payload differences.

## Status: v1 invite tokens landed

During a v1 upgrade, generated invites are captured into
`v1UpgradeInviteTokensById` keyed by the v1 import id with `identityHash` and
`encryptionKey`. `/v1-upgrade-status` now returns them once on `finished` and
clears them, matching TS. Test: `TestCaptureV1InviteTokens`.

## Status: environment settings landed

`z-environment-settings` creates a role + environment, updates
`autoCommit`, and asserts the graph. Capture alignment now canonicalizes
differing environment UUID segments in paired key/blob paths, since created
environment ids are per-core.

Revocation end-to-end remains blocked: the API authorizer rejects synthetic
devices (no trusted chain / or they encrypt envs). A real device flow is
required; no unsafe seed was kept.

## Status: manual CI and app settings

- `.github/workflows/core-contract.yml` is `workflow_dispatch` only: brings up
  the parity stack, seeds it, runs the harness, uploads artifacts.
- `zz-app-settings` updates `autoCaps`/`autoCommitLocals` and asserts the graph.
- Tier 1 now runs 10 scenarios.

## Status: app delete landed

`zzz-app-delete` creates a temporary app and deletes it, asserting the app is
gone. The TS core crash was a harness context bug: `newAppId` was never
resolved, so `DELETE_APP` received the literal placeholder. The runner now
resolves it and refreshes context after `CREATE_APP`.

Device approval remains uncovered: the seeded device grant is expired, and
`APPROVE_DEVICES` creates no device from a fresh grant in this flow.

## Status: device approval landed

`zzz-device-approval` runs the full two-token flow:
`APPROVE_DEVICES` -> fetch the emailed token from the harness sidecar ->
`LOAD_DEVICE_GRANT` -> `ACCEPT_DEVICE_GRANT`, then asserts the loaded grant
state is cleared. The encrypted token is composed as
`identityHash_encryptionKey`; the sidecar resolves the email token by the
grant's identity hash from the disposable DB.

Tier 1 now runs 12 scenarios, both cores, transcript + API + WS types.

## Status: server key revocation

`zzz-server-delete` creates a server ENVKEY and deletes it, asserting the
server is gone. No TS-core unfreeze was needed: `CREATE_SERVER` and
`DELETE_SERVER` both run normally. Local-key deletion was already covered by
`inheritance`.

The pubkey-revocation request flow is still not exercised end-to-end: the
shared API has `getPubkeyRevocationRequest` calls commented out when users and
devices are removed (`public/app/api/shared/src/graph.ts`), so no request rows
are created for a client to process.

## Status: device revocation

`zzz-device-revoke` approves and accepts a fresh device, then revokes the
previous sandbox device from the new one, asserting `deactivatedAt`. The old
device has envs encrypted to it, so this covers the non-immediate revocation
path.

The accepted device cannot revoke itself: `ACCEPT_DEVICE_GRANT` replaces the
single core's account identity. Revoking the freshly accepted device would
need a second core/device session.

`blockEnv` resolution now matches the app environment's role, so graph
iteration order cannot select a different focused environment between cores.

## CI fix: Go core config dir

GitHub runners set `XDG_CONFIG_HOME`. The Go core preferred it over
`HOME/.config`, so it generated a different device key and rejected the
harness WebSocket token with 401. `run.sh` now pins `XDG_CONFIG_HOME` to the
copied sandbox home for the Go core.
