# config-inheritance Specification

## Purpose
Defines how configuration inheritance is recorded, distributed, refreshed, and
repaired, and what readers may rely on when an inheritance part is missing.

## Requirements

### Requirement: Inheritance reference and metadata

A committed environment SHALL record each inherited variable as a reference to a
base environment, and its inherits metadata SHALL list every referenced base
environment with the keys inherited from it. A base environment MUST be a
non-branch sibling within the same app.

#### Scenario: Inherited variable is committed as a reference

- **WHEN** a variable in an environment is set to inherit from a sibling base environment and the environment is committed
- **THEN** the committed env part stores `inheritsEnvironmentId` for that variable with no value
- **AND** the committed inherits metadata lists the base environment id with that variable key

#### Scenario: Branch is not a valid base

- **WHEN** a variable is set to inherit from a branch sub-environment or from an environment in another app
- **THEN** the reference is rejected or discarded and no inheritance metadata records it

### Requirement: Override snapshot and key distribution

A commit that writes inheritance references MUST upload an override snapshot
sealed under an override-specific symmetric key, and MUST distribute that key to
every permitted active user device and every active local and server envkey on
the inheriting environment in the same request. For a block environment, the
connected app environments that share its composite count as inheriting. A missing key MUST fail the
commit instead of silently omitting the part.

#### Scenario: First commit of inherited variables

- **WHEN** an environment with inherited variables is committed and no override key exists yet
- **THEN** the commit creates the key, uploads the override snapshot for each referenced base environment, and wraps the key for all permitted devices and inheriting envkeys
- **AND** a subsequent envkey fetch returns the override part

#### Scenario: Base environment change refreshes inheritors

- **WHEN** a base environment is committed with changed values
- **THEN** the override snapshots and keys of every sibling that inherits from it are refreshed in the same commit

#### Scenario: Missing key fails closed

- **WHEN** a required config key is absent while wrapping a value for a recipient
- **THEN** the commit fails with an error naming the missing path instead of sending a partial payload

### Requirement: Inheritance repair

`envk commit --repair-inheritance <app> <environment>` SHALL repair an
environment whose override parts or keys are missing by resolving inherited
values from the base environments and committing a fresh snapshot and key
distribution. The repair MUST be idempotent and MUST NOT change variable values.
`--dry-run` SHALL report the planned repair without writing.

#### Scenario: Repair an unkeyed environment

- **WHEN** the repair runs for an environment whose inherited variables have no override key
- **THEN** it mints the key, seals a snapshot from the current base values, commits the snapshot and keys, and records a version entry with a repair message
- **AND** `envk-source` for that environment includes the inherited variables

#### Scenario: Dry run

- **WHEN** the repair runs with `--dry-run`
- **THEN** it reports each referenced base environment, each resolved or omitted variable, and whether a key is missing, without writing any data

#### Scenario: Repair is idempotent

- **WHEN** the repair runs twice for the same environment
- **THEN** the second run writes a new snapshot and nonce with the same values and does not duplicate variables

#### Scenario: Base value missing

- **WHEN** a referenced variable is not defined in its base environment
- **THEN** the repair omits it from the snapshot and reports it as omitted

### Requirement: Reader behavior for missing override parts

A consumer that cannot decrypt or find an override part MUST omit the inherited
variable rather than emit an empty or stale value. An inherited value marked
undefined MUST remove the variable, and an inherited empty string MUST be emitted
as an empty value.

#### Scenario: Envkey has no override part

- **WHEN** an envkey fetch response contains no inheritance override part for a referenced base environment
- **THEN** the inherited variable is absent from the resolved environment

#### Scenario: Undefined and empty inherited values

- **WHEN** a base environment marks an inherited key undefined or sets it to an empty string
- **THEN** the resolved environment omits the variable or emits an empty value respectively
