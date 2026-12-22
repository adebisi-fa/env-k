# Core-contract harness

Local, opt-in contract tests for the core process public surface. Runs the same
action scenario against the frozen TypeScript core and the Go core, then compares
scenario assertions and decrypted API payloads.

This complements, not replaces:

- `public/app/client/cli` Go unit tests
- `scripts/parity` CLI command corpus
- `docs/drop-in-gate.md` state compatibility gate

## What it covers

- `GET /state` snapshots
- `POST /action` for client and forwarded API actions
- core routes and WebSocket push frames
- read-after-write semantics (fetch/commit/delete/local override/inheritance)
- decrypted `UPDATE_ENVS` keys and blobs, including inheritance override
  snapshots
- `/fetch` responses decrypted with the shared envkey-source parser, so
  inherited values are checked the way a client sees them

Tier 1 scenarios live in `scenarios/tier1/`: `block-connect`,
`environment-create`, `environment-settings`, `rbac-environment-role`,
`app-settings`, `app-delete`, `device-approval`, `device-revoke`,
`server-delete`, `env-lifecycle`, `inheritance`, `locals`, `pending-reset`,
and `rotation`. The `z-`/`zz-`/
`zzz-` prefixes run delete-heavy and mutation scenarios after rotation. Add tiers by directory
and select with `--tier=N`.

## Prerequisites

- Linux host with Docker, Node 24, Go, `jq`, `mkcert`
- the parity stack brought up once (`scripts/parity/up.sh` does this)
- `scripts/parity/.state/seed.sql` and `public/app/client/cli-ts/build/envkey-core.js`

The harness never touches the host `~/.envkey` or `~/.config/envkey`; both cores
run with sandbox HOMEs, and the Go core uses alternate ports
(`19147/19148/19149`).

## Run

```bash
# Tier 1 (default)
scripts/core-contract/run.sh --tier=1

# One scenario
scripts/core-contract/run.sh \
  --scenario=scripts/core-contract/scenarios/tier1/locals.json

# One side only, or skip comparison
scripts/core-contract/run.sh --tier=1 --ts-only
scripts/core-contract/run.sh --tier=1 --go-only
scripts/core-contract/run.sh --tier=1 --no-compare
```

Artifacts land in `scripts/core-contract/.state/out/`:

- `ts-transcript.json`, `go-transcript.json`
- `ts.norm.json`, `go.norm.json`
- `ts-api.json`, `go-api.json` when request capture decrypts
- `ts-run.log`, `go-run.log`, `go-core.log`

## How comparison works

1. `runner.js` posts actions and records results, payloads, and a `/state`
   projection (`graph`, `envs`, `changesets`, `pendingEnvUpdates`).
2. nginx records API request bodies (`contract-record.log`).
3. `decrypt_capture.js` unwraps `keys.users` rows for the sandbox device with
   its private encryption key. Keyable rows are opened with the generated
   envkey's private key from `GENERATE_KEY`, and blobs with those keys plus the
   symmetric keys the core already holds in `/state` (normal commits only share
   newly generated keys, so most blob keys are not on the wire). Keys are
   replaced by path-ordered `<key:N>` aliases, so parts that share a key on one
   core must share it on the other. Rows for other recipients are recorded as
   opaque paths so the recipient set is still compared.
4. `normalize.js` replaces generated ids (whole values and inside composite
   paths), timestamps, and volatile fields with stable placeholders.
5. `compare.js` deep-diffs the normalized transcripts (and API captures when
   present), printing the JSON path of each difference.

The state contract is the resolved env values for the environment ids the
scenario declares in `focusEnvIds`. Generated graph objects, changesets, and
per-core symmetric keys are excluded; scenario assertions cover the rest. A
no-op commit now fails because the focused env state differs.

`fetchEnvkey` steps call `/fetch` for a local key's generated envkey and decrypt
the response with `contract-fetch` (`public/sdks/envkey-source/cmd/contract-fetch`),
which uses the same parser as envkey-source. The `inheritance` scenario also
revokes the local key and asserts its graph object is gone.

## Inventory

```bash
node scripts/core-contract/inventory.js
```

Reads TS action enums plus the Go dispatch tables and writes
`coverage-report.md`. Every action missing from Go must be classified in
`coverage.json`; unclassified actions fail the command. Current result:
274 TS actions, 182 Go actions, 0 unclassified.

## Unit tests

No stack required:

```bash
node --test scripts/core-contract/test/*.test.js
```

These cover normalization aliasing, the deep diff, the scenario runner against a
fake core, and decrypted capture of a user key plus an env blob.

## Limits

- Tier 1 assumes a single sandbox user device; other recipients' rows are
  compared by path only, not decrypted.
- Route and WS-type inventories compare TS registrations with the Go tables;
  WS frames are captured and compared after dropping documented progress frames
  (`envActionStatus`, `importStatus`) and account-scoped org-socket updates.
- The full TS↔Go run needs the parity Docker stack; CI is intentionally not
  wired.
