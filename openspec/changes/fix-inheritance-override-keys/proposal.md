# Proposal

## Why

Inheritance stores a per-variable reference in the inheriting environment, but the
value that readers actually consume lives in a separate `inheritanceOverrides`
part sealed under its own symmetric key. The Go CLI's commit sends `"keys": {}`
and writes an override part only when a key already exists, so a commit that first
introduces inheritance (or that changes the base environment) can write the
reference and even the snapshot without ever distributing the override key.
`envk-source` and generated envkeys then receive no override part and silently
omit the inherited variables, while `envk export` still prints them because it
resolves from the base environment's own blob.

OSCOED Services → Development reproduces this: three variables inherit from
Production, the commit came from `cli/2.9.13`, and `/fetch` has no
`inheritanceOverrides` part for the app environment even for a newly generated
local key. The connected Gotenberg block, whose inheritance was written by a
complete client, works.

## What Changes

- `UPDATE_ENVS` from the Go CLI SHALL include the encrypted-key half for every
  committed environment: user-device keys, keyable-parent keys, and block
  keyable-parent keys, with a signed trust chain when any keyable parent is
  present.
- Committing an environment SHALL refresh the inheritance-override snapshot and
  key for every sibling environment that inherits from it, so base-value changes
  propagate.
- Commits SHALL mint a missing inheritance-override symmetric key instead of
  silently skipping the part, and sealing a blob whose key is absent SHALL fail
  closed.
- A new `envk commit --repair-inheritance [app] [environment]` mode SHALL repair
  an environment whose override parts were never keyed: resolve inherited cells
  from their base environments, mint the override key, seal a fresh snapshot,
  wrap the key for every permitted user device and every local/server envkey on
  the environment, and commit the result with an empty changeset carrying a
  repair message. `--dry-run` SHALL report what would be repaired without
  writing.
- The repair is idempotent; a second run rewrites the same values with a new
  nonce.

Out of scope: changing inheritance semantics, the parser's resolution rules,
the server payload format (already supported), and inherited variables whose
base environment does not define the key.

## Capabilities

### New Capabilities
- `config-inheritance`: how inheritance references, metadata, override snapshots,
  and override-key distribution are written, refreshed, and repaired, and what
  readers may rely on when a part is missing.

### Modified Capabilities
- None.

## Impact

- `public/app/client/cli/internal/coreproc/server/commit.go`: send the keys half,
  refresh inheriting siblings, add the repair mode.
- `public/app/client/cli/internal/coreproc/server/keywrap.go`: fail closed for
  required keys; reuse the wrapper for full-recipient override distribution.
- New `public/app/client/cli/internal/coreproc/server/inheritance.go`: snapshot
  resolution, key minting, recipient wrapping, sealing.
- `public/app/client/cli/internal/cmd/`: `commit` flag and validation, `--dry-run`
  reporting.
- Tests: `coreproc/server` commit/repair tests; first inheritance coverage in
  `public/app/server/internal/blob` and `internal/fetch`.
- Operators must restart the core (`envk core restart`) and run the repair once
  per affected environment; the desktop sidecar picks the fix up on its next
  release.
