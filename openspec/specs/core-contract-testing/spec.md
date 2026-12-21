# core-contract-testing Specification

## Purpose

Defines a local contract harness that proves the Go core process behaves like
the frozen TypeScript core for the public HTTP/action surface.

## Requirements

### Requirement: Dual-runner scenario execution

The harness SHALL execute the same declarative scenario against the frozen
TypeScript core and the Go core, with isolated sandbox config directories and a
fresh API seed for each runner.

#### Scenario: Same scenario, both cores

- **WHEN** a scenario is run
- **THEN** both runners start from the same seed and config snapshot
- **AND** each step's action result, `/state` projection, and API requests are recorded

#### Scenario: Runner isolation

- **WHEN** the harness runs
- **THEN** it does not use or modify the host `~/.envkey`, `~/.config/envkey`, or a host core on the default ports

### Requirement: Decrypted equality

The harness SHALL compare decrypted API payloads, not ciphertext: unwrap
recipient keys with fixture private keys, decrypt blobs with the unwrapped key,
and compare plaintext JSON. Random nonces, generated IDs, and timestamps SHALL
be normalized; key-sharing relationships SHALL be preserved.

#### Scenario: Equal payloads

- **WHEN** TS and Go send the same action
- **THEN** every decrypted blob matches exactly
- **AND** every recipient receives a key that decrypts the same plaintext
- **AND** parts that share a key on one side share it on the other

#### Scenario: Ciphertext differences are ignored

- **WHEN** the only differences are nonces, key bytes, generated IDs, or ordering
- **THEN** the comparison still passes

### Requirement: Lifecycle assertions

Every write scenario SHALL assert from the reader side after the write: fetch,
decrypt, and resolve, or a `/state` projection. Scenarios SHALL start from a
realistic broken precondition rather than pre-seeding the derived state under
test.

#### Scenario: Delete then read

- **WHEN** a variable is deleted and committed
- **THEN** the next read shows it absent and no meta cell remains

#### Scenario: Local override then delete

- **WHEN** a local override is set and committed
- **THEN** the resolved environment uses it
- **AND** after deletion and commit the base value returns

### Requirement: Interface inventory

The harness SHALL generate a coverage inventory from the TS core registrations
and the Go dispatch tables. Every action, core route, and WS type SHALL be
marked tested, intentional-exclusion, or unsupported, with a reason.

#### Scenario: Unclassified action

- **WHEN** the inventory finds an action with no classification
- **THEN** the local gate reports it as a failure

### Requirement: Local-first operation

The harness SHALL run locally from one command. CI integration SHALL be opt-in
and SHALL NOT be required for the local workflow.

#### Scenario: Local run

- **WHEN** a developer runs the harness for a tier
- **THEN** the stack boots, both cores run, the diff is reported, and the exit code reflects the result

#### Scenario: CI disabled

- **WHEN** no CI job is configured
- **THEN** the harness still works locally
