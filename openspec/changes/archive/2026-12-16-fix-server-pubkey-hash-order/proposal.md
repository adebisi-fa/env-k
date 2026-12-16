# Proposal

## Why

`envk-source` failed every fetch from a migrated Go server with
`Signer not trusted.` even though the envkey, trust chain, and signed trusted
root were present. The Go server computed the env key's `encryptedByPubkeyId`
by hashing the **stored** pubkey bytes. Rows written or re-marshalled by Go have
map keys sorted (`encryptionKey` before `signingKey`), so the id differed from
the TS `getPubkeyHash` id (`signingKey` first) that keys the signed trust chain
and trusted root. The lookup missed and envk-source rejected the signer.

## What Changes

- Compute pubkey ids with canonical TypeScript property order
  (`{keys:{signingKey,encryptionKey},signature?}`) regardless of how the stored
  row was serialized.
- Keep the empty-pubkey guard and the invalid-JSON fallback.
- Add a regression test covering TS-ordered, Go-sorted, and no-signature
  pubkeys.

## Capabilities

### New Capabilities

### Modified Capabilities

- `api-server-wire-protocol`: pubkey ids match the TypeScript client hash even
  when rows were re-serialized by Go.

## Impact

- `public/app/server/internal/crypto/crypto.go` and its tests. No schema or wire
  shape changes; ids become TS-consistent.
