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

Weak or helper-only tests remain for: firewall import merge strategies (High
#6), action-diff filtering (#10), retry delays (#11), org export inheritance
metadata (#14), `importCliUsers` through a real import (#15), imported default
environment-role settings (#16), strict positional args, and the `envs show
--keys` alias. Their code was inspected and is fixed; the next pass should
replace those oracles rather than add more shape assertions.
