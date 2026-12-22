# Parity Re-Audit — 2026-12-21

Re-review of the 27 core-process and 15 CLI findings in
[cli-core-parity-audit-2026-12-12](cli-core-parity-audit-2026-12-12.md). The
first audit's "fixed" status was re-tested against a stricter rule:

> A row counts as fixed only when a test starts from the broken precondition,
> runs the production path, and asserts the observable result. Payload shape or
> a fixture that pre-seeds the correct state does not count.

The inheritance-override miss (`commit` sent no keys) came from the old rule:
its regression test seeded the override key first and checked only the blob.

## Summary

| Group | Rows | Confirmed fixed before | Incomplete, fixed now | Remaining partial |
|---|---|---|---|---|
| Core High | 9 | 8 | 1 (`CLEAR_ORPHANED_BLOBS` wiring) | 0 |
| Core Medium | 18 | 15 | 3 (lifecycle truthiness, stale reencrypt targets, explicit empty selection) | 0 |
| CLI P1/P2/P3 | 15 | 11 | 2 (`envs set --message` interactive, log page size) | 2 (JSON parser error shape, global `--verbose`) |

All 27 core findings are code-complete. Six of them (firewall import, diff
filtering, retry constants, export fidelity, `importCliUsers`, default role
settings) still have weak or helper-only tests; they are coverage debt, not
known behaviour gaps. Two CLI findings remain partial by design decision.

## Incomplete core rows, fixed in this pass

### `deactivatedAt` / lifecycle timestamps (High #18, #27 and new gaps)

`truthy` only accepts booleans; DB bodies carry numeric timestamps. Fixed by
using `jsTruthy` for `deactivatedAt`, `deletedAt`, `acceptedAt`, and
`redeemedAt` across the core. This also fixed two new gaps found while
re-auditing:

- `EXPORT_ORG` included deactivated/deleted org and CLI users in the archive.
- Invites, device grants, and recovery keys with numeric `acceptedAt` /
  `redeemedAt` stayed in the wrap set.

Tests: `TestCLIDeviceSelection` now covers a numeric-deactivated
`orgUserDevice`; `TestExportOrgExcludesDeactivatedUsers` decrypts the archive
and asserts the dead CLI user is absent.

### Reencrypt stale targets (Medium #19)

`REENCRYPT_ENVS` now drops environments without `envUpdatedAt` (and locals
without `localsUpdatedAtByUserId`) before fetching, succeeds without posting
when nothing remains, and skips the post when the generated payload is empty.
Test: `TestReencryptEnvsFiltersStaleTargets`.

### Explicit empty selection (Medium #26)

An explicit empty `pendingEnvironmentIds` now commits nothing in every mode,
including `initEnvs` and `upgradeCrypto`, matching the TS selection branch.
Test: `TestCommitEnvsExplicitEmptyPendingIDsInitEnvs`.

### Orphan purge after graph actions (High #8)

The action success block now calls `clearOrphanedBlobs` after every successful
graph action, before root-replacement processing, matching `handler.ts`.
Test: `TestGraphActionPurgesOrphanedBlobs`.

### Root replacements during reencrypt (new)

`REENCRYPT_ENVS` mirrors `skipProcessRootPubkeyReplacements: true`; a queued
replacement can no longer turn a successful rotation into a failed action.

## CLI rows

Fixed now: interactive `envs set --message` now asks `Commit all changes?`
instead of returning "Missing required arguments"; text-mode log paging reads
the terminal size (24-row fallback).

Still partial, deliberately:

- JSON parser/validation failures use `{"ok":false,"error":…}` instead of the
  yargs `{"ok":false,"message":…}` shape. Changing `Mode.Fail` changes command
  failures too, so it needs a parser-specific path.
- Global `--verbose` is registered and ignored. TS uses it for project
  detection and `apps current` extras.

## New gap found after the re-audit: local overrides cannot commit (High)

Setting a local override (`envs set -l --commit`) failed with
`environment app|user not found`. The commit loop treated every non-environment
id as an error, never wrote the `locals` envelope, and never wrapped the locals
key for the user's devices or local/server envkeys. `envk-source` therefore
showed the base (inherited) value.

Fixed:

- `commitEnvs` recognises `parentId|userId` locals ids, writes
  `blobs[parent].locals[user]` with env/meta/changeset, and initializes missing
  locals keys through `initEnvParams`.
- `distributeLocalsPartKeys` wraps locals env/meta/changesets for users who can
  read them and the locals env key as `localOverrides` for the matching local
  and server envkeys (app and block paths).

Tests: `TestCommitLocalsOverride` (seeded locals + keyable decryption) and
`TestCommitLocalsOverrideInitializesKeys` (first override, no keys). Live check
on OSCOED: a temporary local override appeared in `/fetch` under `locals` and in
`envk-source` output; probes were removed afterwards.

## Deleted variables resurrect (found after the locals fix)

`commitEnvs` copied the previous meta blob unchanged. `envBase` overlays
meta-only cells back into the environment, so a deleted variable reappeared on
the next read/commit. Local override removal also stored an `isUndefined`
tombstone, which stayed in the locals table.

Fixed:

- Build meta from the variables present in the committed env, keeping only
  `inheritsEnvironmentId`/`isEmpty`/`isUndefined`; deleted keys disappear.
- `envs set --remove -l` dispatches `REMOVE_ENTRY` for local overrides instead
  of storing `isUndefined`.

Tests: `TestCommitDropsDeletedVariableFromMeta`, plus the locals commit tests.
Live OSCOED check: probe overrides removed permanently; `MONGO_URL` local
override remains `.13` in `envk-source`.

## Commit did not fetch missing environments (found by the core-contract harness)

The first live TS↔Go scenario through direct `/action` showed Go failing with
`environment ... is not fetched` where TS fetched the env first. `commitEnvs`
now fetches any parent whose env/meta/inherits rows are absent before building
the payload, matching TS `fetchRequiredEnvs`.

Tests: the harness Tier 1 `env-lifecycle`, `locals`, and `pending-reset`
scenarios now pass on both cores, including decrypted `UPDATE_ENVS` payloads.

## Test-oracle debt

Resolved 2026-12-22 for the six core rows:

- Firewall import merge strategies: `TestApplyImportedFirewallUsesMappedRolesAndStrategies`.
- Action-diff filtering: `TestNonFetchActionResponseDiffsOmitEnvs` through the real `/action` handler.
- Retry delays: `TestAPIRetriesGatewayFailures` records the production 1.5s/3s sleeps.
- Org export inheritance metadata: `TestExportOrgMergesInheritanceMetadata` decrypts the archive.
- `importCliUsers`: `TestImportOrgHonorsImportCliUsersFalse` and the true-path test run `importOrg`.
- Default environment-role settings: `TestImportOrgAppliesDefaultEnvironmentRoleSettings` runs `importOrg`.

Resolved 2026-12-22 for the two remaining CLI rows:

- Strict positional args: `TestStrictLeafPositionalArgs` now asserts Cobra's
  `unknown command "extra"` rejection, not just a non-zero exit.
- `envs show --keys`: `TestEnvsShowKeysAliasFiltersLikeVars` runs the command
  through a fake core and proves `--keys FOO` filters exactly like `--vars FOO`.

No named test-oracle debt remains in this audit.

## Commit redistributed every env key (found by the core-contract harness)

With blob decryption working, the first three `UPDATE_ENVS` requests from the
two cores no longer matched: TS sent only the changeset key per device, Go sent
`env`, `meta`, `inherits`, `changesets`, and override keys on every commit.
TS `envParamsForEnvironments` passes `newKeysOnly`, so a normal commit reuses
existing key shares and only distributes a key when it was just generated.

Fixed in `distributeEnvPartKeys`, `distributeLocalsPartKeys`, and
`distributeInheritance`: env/meta/inherits keys and `localOverrides` keyables are
wrapped only when the key was absent before the commit. Changeset keys still go
out on every commit (TS does the same), and `initEnvParams` keeps wrapping keys
for genuinely new environments.

Tests: `TestCommitLocalsOverride` now asserts existing keys are not resent;
`TestCommitLocalsOverrideSharesNewKeys` covers the new-key path. Tier 1
`UPDATE_ENVS` captures now match key-for-key.

## First local override lost its changeset (same harness run)

The first locals commit with no locals keys wrote the synthetic
`IMPORT_ENVIRONMENT` changeset from `initEnvParams` instead of the pending
action, and dropped the commit message. TS generates missing keys inside a
normal commit, so it writes the real pending `UPDATE_ENTRY_VAL` changeset and
message.

Fixed: `initEnvParams` accepts an optional pending-changeset context; a normal
`commitEnvs` passes the per-environment pending actions and message, while
explicit `initEnvs`/`upgradeCrypto` calls keep the synthetic import.

Tests: `TestCommitLocalsOverrideInitializesKeys` now decrypts the first locals
changeset and asserts both the action type and message.

## Inheritance is now checked from the client side

The TS core does not expose decoded override snapshots through `/state`, and
`repairInheritance` is Go-only, so a state assertion could not act as the
oracle. The harness now creates a local key, fetches its generated envkey's
`/fetch` response, and decrypts it with the shared envkey-source parser. The
`inheritance` scenario is Tier 1: it asserts the inherited base value, commits a
base change, and asserts the sibling's next fetch sees the new value. Decrypted
`UPDATE_ENVS` captures also compare the override snapshot plaintext.

## Keys-only fetch could poison the next commit (found by the fetch oracle)

Creating a local key fetches env keys with `keysOnly`, which stores
`{key, env: {}}` for every environment. A later commit treated that empty entry
as fetched, built the payload from pending edits only, and dropped the
environment's other variables. The same fetch also honored a persisted
`envsFetchedAt` that was newer than the data it had, so a fresh core could stay
empty forever.

Fixed:

- `commitEnvs` treats an env part with an empty `env` map as unfetched and
  fetches the parent before building the payload.
- `fetchEnvs` forces a full merge (ignoring the stale `envsFetchedAt` gate) when
  a requested parent has no local env parts.
- Fetch still sends `graphUpdatedAt`; the API requires the stamp even for
  `FETCH_ENVS`.

Tests: `TestFetchEnvsForcesFullWhenLocalEnvsMissing` plus the inheritance
scenario assertions for retained base/sibling keys. Without these, the base
commit silently removed staging's `PARITY_KEY3` and the sibling fetch stayed on
the old value.

## Pending diffs were built against an empty base (found with keyable decryption)

`UPDATE_ENTRY_VAL` on an environment that was fetched keys-only computed its
pending diff against `{}`, producing `add` where TS (with the env in memory)
produced `replace`. The commit later fetched the base and wrote the right final
environment, so only the changeset history diverged.

Fixed: `envUpdate` fetches a parent whose env part is missing or empty before
computing the pending diff. Test: `TestUpdateEntryValFetchesBeforePendingDiff`.

The harness now also decrypts keyable rows with the generated envkey private key
carried by `GENERATE_KEY`, aliases shared keys across env and keyable rows, and
compares non-actor recipient paths. The inheritance scenario revokes the local
key and asserts the graph object disappears.

## Env rotation lost data and history (found by the rotation scenario)

`REENCRYPT_ENVS` rotated against cached state. A keys-only env entry sealed an
empty environment; changeset history was only partial; and override keys were
generated for the wrong direction of each sibling pair without re-sealing the
override snapshot.

Fixed:

- Fetch the rotated parents' envs and changesets with a full, forced fetch
  before building the rotation payload.
- Rotate override keys for ordered (inheriting, base) pairs that already have
  a composite, re-seal the existing override cells, and re-wrap both user and
  keyable shares.

Tests: `TestReencryptEnvsFetchesEmptyEnvs` plus the Tier 1 `rotation` scenario
(local key fetch, rotate, fetch again). The harness also canonicalizes changeset
ids to `<changeset>` and sorts re-encrypted changesets by stable content, since
ids and map key order are generated per core.

## Block connect did not load the block's envs

`CONNECT_BLOCKS` granted graph access but never fetched the connected block's
env parent, so the block env stayed absent from client state even though TS
loads it after the grant.

Fixed: after a successful `CONNECT_BLOCKS`, fetch each connected block parent
with a forced full env fetch. Test: Tier 1 `block-connect` disconnects and
reconnects `parity-block`, then asserts the new app-block and block env exist.
