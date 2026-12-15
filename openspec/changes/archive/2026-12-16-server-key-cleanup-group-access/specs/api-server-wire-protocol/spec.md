# Spec Delta

## ADDED Requirements

### Requirement: Graph action key cleanup parity

The Go API server SHALL delete encrypted-key rows on the same graph actions as the TS server: replaced expired device grants and accepted device grants SHALL drop grant key material, and app access changes/deletion SHALL hard-delete keys users lose through the app or its connected blocks.

#### Scenario: Device grant replacement or acceptance

- **WHEN** a device grant is replaced after expiry or accepted into a device
- **THEN** the grant's encrypted-key rows are hard-deleted via its grant id key namespace

#### Scenario: App access removal

- **WHEN** an app access grant changes to a role with fewer permissions or is removed, or the app is deleted
- **THEN** affected users' encrypted-key rows that no longer pass authorization are hard-deleted

### Requirement: Group-based app and block authorization parity

The Go API server SHALL resolve app roles and app/block connections through group associations matching TS precedence, including direct app-user-group, app-group-user, app-group/user-group and app-block group combinations.

#### Scenario: Role through user group

- **WHEN** a user belongs to a group granted an app role
- **THEN** the user's app role and environment permissions include that group role

#### Scenario: Block connection through app and block groups

- **WHEN** an app and block are linked via app/block group associations
- **THEN** block permissions and connected app/block lookups include that connection
