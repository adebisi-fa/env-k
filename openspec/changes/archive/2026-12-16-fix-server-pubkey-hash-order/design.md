# Design

## Context

Clients identify keyables by `getPubkeyHash(pubkey)`:
`sha256(JSON.stringify({keys:{signingKey,encryptionKey}, signature?}))`.
`encryptedByPubkeyId` on fetched env material, generated-envkey ids, device
ids, and every key in a signed trusted root/trust chain use that value.

The Go server used `GetPubkeyHashRaw`, which compacted and hashed the raw JSON it
was given. That is correct only while the bytes keep the client's property
order. When a pubkey lives in a `map[string]any` (decoded DB body, trust-root
map, re-saved key row), Go's `json.Marshal` sorts map keys, so the stored form is
`keys:{encryptionKey,signingKey}` and hashes differently. The signed trust data
still carries ids computed over the original order, so lookups by the stored-form
id fail — exactly the `Signer not trusted.` failure in envk-source.

## Goals / Non-Goals

**Goals:**
- One pubkey id per key, independent of storage serialization and producing the
  TS value.
- No behavior change for already TS-ordered bytes.

**Non-Goals:**
- Change trust-chain formats, signatures, or client code.
- Re-key existing database rows; ids are derived at read/write time.

## Decisions

- Canonicalize inside `GetPubkeyHashRaw`: decode to the typed `Pubkey`
  (`signature` omitempty), re-encode with `SetEscapeHTML(false)` in field order
  `keys{signingKey,encryptionKey}, signature`, then sha256.
- Fall back to the previous compact-bytes hash when the input is not a pubkey
  object with both key parts, preserving the empty and malformed handling.
- Keep `GetPubkeyHash(Pubkey)` as-is; struct field order already matches TS.

## Risks / Trade-offs

- [ids computed from intentionally non-canonical bytes change] -> only callers
  hashing arbitrary JSON change; real pubkeys have exactly these fields, and the
  regression test covers the three observed shapes.
