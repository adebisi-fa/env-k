# Proposal

## Why

The Go core process drifted from the TypeScript core in four env-decryption/fetch paths: LOAD_INVITE/LOAD_DEVICE_GRANT/LOAD_RECOVERY_KEY still required blobs for keys-only responses, env/changeset decryption skipped `encryptedById` keyable verification, graph-action prefetch fetched full blobs instead of keys-only and dropped changeset-only requirements, and a fetch with no changesets returned cleared `changesetsFetchedAt`.

## What Changes

- Decrypt keys-only `LOAD_*` env/changeset responses without requiring blobs, installing response graph/trust state before decrypt and rolling back or clearing trust on failure.
- Verify every `encryptedById` keyable with `verifyOrgKeyable` before decrypting env and changeset keys.
- Make graph-action env prefetch keys-only, honor both env and changeset requirements, and only clear `changesetsFetchedAt` for updated parents like TS.

## Capabilities

### New Capabilities

### Modified Capabilities

- `cli-commands`: Go core process env decryption and fetch behavior matches TS keys-only, keyable-trust, graph-action prefetch, and changeset timestamp semantics.

## Impact

- `public/app/client/cli/internal/coreproc/server`: env/key decrypt, lifecycle/recovery loads, graph-action prefetch callers, and regression tests.
