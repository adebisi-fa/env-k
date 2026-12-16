# Spec Delta

## ADDED Requirements

### Requirement: Canonical pubkey id hashing

The API server SHALL compute a pubkey id as
`sha256(JSON.stringify({keys:{signingKey,encryptionKey}, signature?}))` in that
canonical TypeScript property order, independent of the order of the stored
JSON. Empty pubkeys SHALL yield an empty id and non-pubkey JSON SHALL keep the
prior raw-byte fallback.

#### Scenario: Stored order does not change the id

- **WHEN** the same pubkey is stored with `signingKey` first (TS order) and with `encryptionKey` first (Go map order)
- **THEN** both hash to the same id

#### Scenario: Envkey fetch signer matches the trust chain

- **WHEN** `/fetch` returns a generated envkey whose key rows were re-serialized by Go
- **THEN** `encryptedByPubkeyId` equals the id used in the signed trust chain and trusted root, so envk-source accepts the signer
