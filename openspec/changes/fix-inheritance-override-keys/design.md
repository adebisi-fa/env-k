# Design

## Context

See `proposal.md` for motivation. The relevant mechanics as implemented today:

- A variable inherits by storing `{inheritsEnvironmentId}` in the committed env
  blob. The resolved value comes from a sibling part sealed under
  `<inheritingEnvId>||env||<baseEnvId>` (`inheritanceOverrides`), not from the
  reference itself (`sdks/envkey-source/parser/parser.go:724-782`).
- The Go core commit (`coreproc/server/commit.go`) writes env/meta/inherits and,
  when a key already exists, sibling override blobs. It posts `"keys": {}` and
  never mints an override key.
- The TS implementation this fork replaces (`client/core_process/src/lib/envs/encrypted_keys.ts`)
  generates a missing override key, seals the snapshot, and wraps the key for
  every user device that can read the inheriting environment and for every
  local/server key inheriting from the base.
- The server payload already supports the keys half (user keys, keyable/block
  keyable parents, signed trust chain) and enforces write permission on the
  inherited environment for override blobs.

## Goals / Non-Goals

**Goals:**

- A commit always distributes every part it writes, including inheritance
  override snapshots and their keys.
- A base-environment commit refreshes its inheriting siblings' snapshots.
- A missing override key or snapshot can be repaired in place, per environment,
  without rotating unrelated keys or changing values.
- The failure that produced silent data loss becomes a loud error.

**Non-Goals:**

- Changing the inheritance model, parser resolution, or server wire format.
- Automatic org-wide repair; the operator runs one repair per affected
  environment.
- Re-encrypting or rotating env/meta/inherits/changeset keys.
- Backfilling values that the base environment does not define.

## Decisions

### D1. One inheritance module, two callers

Add `coreproc/server/inheritance.go` holding:

- `inheritedReferences(envWithMeta)` → base environment ids referenced by cells,
  validated as non-branch siblings in the same app.
- `resolveOverrideSnapshot(accountID, inheritingID, baseID)` → `KeyableEnv`-shaped
  map (`{val}` / `{isEmpty}` / `{isUndefined}`), walking chains like the parser;
  keys absent from the base are omitted.
- `ensureOverrideKey(accountID, inheritingID, baseID)` → existing or newly
  generated symmetric key, stored in account state.
- `wrapOverrideKey(accountID, key, inheritingEnvIDs, baseID, toSet)` → user
  device and keyable-parent entries. App environments wrap local/server keys on
  the environment and its branches; block environments wrap the connected app
  environments that share the block environment's composite.
- `sealOverrideSnapshot(snapshot, key)`.

`commitEnvs` and the repair mode both call this module, so the snapshot format
and recipient rules cannot drift.

Alternative: implement only inside `commitEnvs`. Rejected because repair must run
without pending edits and would otherwise duplicate the resolution logic.

### D2. Commits always send the keys half

`commitEnvs` builds `keys.users` for every committed environment: for each org
and CLI user with `read` on the environment, for each active device id, wrap the
existing `env`, `meta`, `inherits`, `changesets`, and override part keys. It
builds `keys.keyableParents`/`blockKeyableParents` for local and server keys on
the committed environment and on connected block environments, wrapping the part
keys for each active generated envkey. When any keyable parent is present it
signs the trust chain. The payload shape is the one the server already accepts.

Why full recipients and not a key-set diff: the diff is derived from the graph,
so a part that was never written is present on both sides and never becomes new
again. Distribution must be driven by the parts being written.

### D3. Base commits refresh inheriting siblings

For each committed base environment, find sibling environments whose committed
cells reference it. For each, resolve the snapshot, ensure a key exists (minting
if needed), and include the sibling's override blob and key rows in the same
`UPDATE_ENVS`. This is the TS `keyable_parents`/`envs.ts` sibling pass.

### D4. Repair is a forced no-op content commit

`envk commit --repair-inheritance <app> <environment>`:

- Requires explicit app and environment; refuses environments with no inherited
  cells.
- Resolves the committed environment (pending edits are not applied).
- Forces the environment into the commit set even when nothing is pending.
- Writes env/meta/inherits unchanged (re-sealed under existing keys), a new
  changeset with empty actions and the message `repair inheritance overrides`,
  and a fresh snapshot + key per referenced base environment.
- The env blob is what bumps `envUpdatedAt` and `envsOrLocalsUpdatedAt`; the
  changeset satisfies the blob-presence check. Together they make every client
  refetch. Without both, the server rejects the payload or devices never see the
  repair.
- `--dry-run` prints, per base environment: missing/current key state, each key
  resolved to value/empty/undefined (the kind, never the secret), and each
  omitted key. It writes nothing; it may fetch envs first when local state is
  stale.

Idempotency comes from re-sealing with a fresh nonce under the existing key (a
key is minted only when absent); values are re-read from the base environment
each run.

Alternative: repair by writing keys and blob only. Rejected: no timestamp change,
so other devices keep a stale fetch marker, and the server's blob validator
rejects env+meta+inherits without a changeset.

### D5. Fail closed only for override keys

Introduce `wrapRequired` for override-key wrapping: an empty key aborts the
commit with the composite path in the error. Other part wraps keep the existing
optional behaviour because optimized empty environments intentionally have empty
keys and plaintext blobs (`initEnvParams`). Making every wrap strict would break
those flows.

### D6. No rotation, minimal blast radius

Repair reuses existing env/meta/inherits/changeset keys and only mints the
override key that is missing. The repair writes one new version entry, one
override part per base environment, and one key row per recipient. Re-running is
safe.

### Multi-platform

The change is pure Go in the shared core with no OS-specific paths, file
formats, or keyring calls. Builds and tests cover Linux, macOS (x86_64 and
aarch64), and Windows through the CLI release matrix; the acceptance run uses
Linux.

### Init keys and the trust chain

Init keys are merged into the commit keys rather than replacing them, because a
commit can now carry both new-environment keys (init) and override keys for
existing environments. The trust chain is signed whenever any keyable-parent
row is present, which the server requires; previously only init keyables did.

### Init and crypto-upgrade commits

Normal commits and repair stay fail-closed on invalid inheritance metadata.
`initEnvs`/`upgradeCrypto` commits skip inheritance distribution with a log when
an existing environment carries legacy invalid references, so a rekey or import
is never blocked by the new validation. The keys half still ships for the rest.

## Risks / Trade-offs

- **Fail-closed wrapping surfaces unrelated gaps** → Error text names the
  environment, base environment, and composite; only override wrapping is
  strict; `--dry-run` gives the same diagnosis without writing.
- **Repair needs write permission on the base environment** → Report the missing
  permission before building the payload (the server would reject anyway).
- **Version noise (one entry per repair run)** → Document "run once per affected
  env"; the message marks it as a repair.
- **Concurrent commits between read and write** → The core already retries
  `UPDATE_ENVS` with the updated graph; the snapshot is recomputed on retry.
- **Connected block environments** → Use the existing connected-block helpers so
  block envkeys are wrapped on the `blockKeyableParents` path; a block whose
  inheritance was already keyed is rewritten with the same values.
- **Other clients still skip the keys half** → Out of scope for this change; the
  fixed core is the only writer shipped by this repo.

## Migration Plan

1. Build the CLI/core and run `go test ./...` in `public/app/client/cli` and
   `public/app/server`.
2. Restart the core (`envk core restart`).
3. `envk commit "OSCOED Services" development --repair-inheritance --dry-run`
   and review the report.
4. Run without `--dry-run`; verify `/fetch` now returns the override part and
   `envk-source` includes the inherited variables. Re-run once to confirm
   idempotency.
5. Dry-run the remaining apps that rely on inheritance; repair any additional
   hits.
6. Release the CLI and bump the desktop sidecar; no server upgrade and no data
   migration are required.

Rollback: restart the previous core binary. Extra override key rows and the new
version entries are inert for older clients.
