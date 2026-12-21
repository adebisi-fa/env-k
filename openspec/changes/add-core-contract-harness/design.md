# Design

## Context

See `proposal.md`. The existing `scripts/parity` stack already boots a local
community API, seeds a synthetic org, builds the frozen TS CLI/core bundle, and
records nginx request bodies. The frozen TS core is `/cli/envkey-core.js`; the
Go core is the `envk core serve` binary with `ENVK_CORE_PROC_*` port overrides.

## Goals / Non-Goals

**Goals**

- One local command runs scenarios against both cores and diffs decrypted
  behaviour.
- Scenarios express actions and read-back assertions; no Go test code needed to
  add a case.
- Inventory makes coverage measurable.

**Non-Goals**

- CLI output parity (existing corpus).
- Capturing WS frames for every scenario in the first cut; the recorder can add
  them later.
- CI gating in the first cut.

## Decisions

### D1. Reuse the parity stack, run sequentially

Both runners need the same API seed. Run TS first, reset the DB to the seed
snapshot, restore the sandbox config, then run Go. Sequential execution avoids
two DBs and two proxies and makes request logs unambiguous.

### D2. Direct core HTTP, UA auth for TS and Bearer for Go

Drive `/action` and `/state` directly, not the CLI. The TS core is UA-only; the
Go core accepts UA and token. The runner derives the sandbox token from the
device key exactly like `record_signed_payloads.js` and sends:

- TS: `User-Agent: EnvKey-Client|Node|<token>`
- Go: `Authorization: Bearer <token>`

Both are public contracts; no CLI dependency.

### D3. Decrypted equality

The recorder reads nginx `$request_body`. For each captured action:

1. Walk `keys.users`, `keys.keyableParents`, and `keys.blockKeyableParents`.
2. Unwrap each `{data,nonce}` with the fixture recipient private key.
3. Decrypt the matching blob with the unwrapped key.
4. Replace key values with symbolic IDs derived from their path; preserve
   equality classes.
5. Compare plaintext blobs, error results, and `/state` projections.

Generated envkeys are supported when the scenario supplies a known
`v1EncryptionKey`, so the generated privkey is decryptable. Tier 1 avoids them.

### D4. State projection, not whole state

`/state` contains volatile fields (`lastActiveAt`, timestamps, fetched markers).
Scenarios assert a projection: graph objects, decrypted `envs`, `changesets`,
and pending updates, normalized. The whole state is still recorded for
debugging.

### D5. Inventory from source

`inventory.js` extracts action names from TS sources and Go tables, plus core
routes and WS types. A checked-in `coverage.json` classifies exceptions
(`unsupported`, `intentional-exclusion`) with a reason. Unclassified items fail
the local gate.

### D6. Local orchestration

`run.sh` uses `scripts/parity/up.sh`, the seed snapshot, Docker for the TS leg,
and host Go for the Go leg with sandbox `HOME` and non-default ports. The
recording nginx config is a copy in `.state/`, never the tracked proxy config.

## Risks / Trade-offs

- **TS core auth/UA drift** → Phase 0 proves one action before scenarios.
- **Fixture keys incomplete for keyables** → Tier 1 limits recipients to the
  sandbox user device; generated envkeys require the known-encryption-key path.
- **Normalization hides real differences** → symbolic IDs are path-derived and
  key equality classes are asserted, not erased.
- **Parity stack heaviness** → local-only; tier flag and scenario filter keep the
  loop short.

## Migration Plan

Add the harness and run Tier 1 locally. Keep CI unchanged. A later opt-in
workflow can call `run.sh --tier=all`; no production code or data migration.
