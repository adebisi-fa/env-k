# Spec Delta

## ADDED Requirements

### Requirement: Core process env decryption and fetch parity

The Go core process SHALL match the TypeScript core for env/changeset decryption and fetch behavior: keys-only LOAD_* responses SHALL decrypt without blobs, every `encryptedById` keyable SHALL be verified before decryption, graph-action env prefetch SHALL fetch only required stale keys with keys-only responses and include changeset requirements, and `changesetsFetchedAt` SHALL only be cleared for parents whose changesets were updated.

#### Scenario: Keys-only LOAD response

- **WHEN** `LOAD_INVITE`, `LOAD_DEVICE_GRANT`, or `LOAD_RECOVERY_KEY` returns env/changeset keys without blobs
- **THEN** the core decrypts the keys without requiring blobs and retains the decrypted env keys

#### Scenario: Untrusted encryptedBy keyable

- **WHEN** an env or changeset key names an `encryptedById` keyable whose trust chain cannot be verified
- **THEN** decryption fails without using that key, and failed LOAD_* flows leave no response graph/trust state behind

#### Scenario: Graph-action prefetch is keys-only

- **WHEN** a graph action needs env keys before wrapping
- **THEN** the core fetches only stale required env/changeset keys, sends `keysOnly`, and fetches changeset-only requirements as well

#### Scenario: No changesets returned

- **WHEN** an env fetch returns no changesets for a parent
- **THEN** `changesetsFetchedAt` for that parent is preserved rather than cleared
