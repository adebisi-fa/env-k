# Core-contract harness

Local, opt-in contract tests for the core process public surface. Runs the same
action scenario against the frozen TypeScript core and the Go core, then compares
normalized state and decrypted API payloads.

This complements, not replaces:

- `public/app/client/cli` Go unit tests
- `scripts/parity` CLI command corpus
- `docs/drop-in-gate.md` state compatibility gate

## What it covers

- `GET /state` snapshots
- `POST /action` for client and forwarded API actions
- read-after-write semantics (fetch/commit/delete/local override/inheritance)
- decrypted `UPDATE_ENVS` keys and blobs for the sandbox user device

Tier 1 scenarios live in `scenarios/tier1/`. `scenarios/wip/` holds drafts that
are not part of a tier yet; the inheritance draft needs an envkey-fetch/decrypt oracle: the frozen TS core
does not expose decoded override snapshots through `/state`, and the repair flag
is Go-only. Add tiers by directory and select
with `--tier=N`.

## Prerequisites

- Linux host with Docker, Node 24, Go, `mkcert`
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
   its private encryption key, then decrypts matching blobs.
4. `normalize.js` replaces generated ids, timestamps, and long key material with
   stable placeholders and drops volatile state fields.
5. `compare.js` deep-diffs the normalized transcripts (and API captures when
   present), printing the JSON path of each difference.

Keyable-parent rows are recorded as opaque paths for now; Tier 1 scenarios do
not create them. Supporting them needs the generated envkey private key, which
the scenario can supply through `v1EncryptionKey` in a later tier.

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

- Tier 1 assumes a single sandbox user device and no keyable parents.
- The inheritance draft is in `scenarios/wip/` pending a TS-oracle fetch path.
- WS frames are recorded by the core but not compared yet.
- The full TS↔Go run needs the parity Docker stack; CI is intentionally not
  wired.
