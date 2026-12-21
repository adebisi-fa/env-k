# Proposal

## Why

The CLI/core port was validated mostly by command output and request-shape
tests. That missed bugs that only appear after a read: deleted variables were
resurrected from a stale meta blob, local overrides never committed, and
inheritance override keys were never distributed. Those are core-process
behaviours, not CLI output.

A local harness that runs the same action scenario against the frozen TS core
and the Go core, then compares decrypted API payloads and read-back state, closes
that gap.

## What Changes

- Add `scripts/core-contract/`, a local-first harness that boots the existing
  parity stack, seeds a contract org with known keypairs, and executes
  declarative action scenarios against both cores.
- Compare **decrypted equality**: unwrap every recipient key, decrypt every
  blob, and diff the plaintext payload plus key-equality relationships.
- Add lifecycle scenarios that start from a broken precondition and assert the
  read-after-write result (set/delete/local override/inheritance/keys).
- Add an inventory gate that lists every TS core action, route, and WS type and
  requires each to be tested or explicitly excluded.
- Keep CI optional: local runner first; a manual workflow later.

Out of scope: CLI command output (existing corpus), production core changes,
macOS/Windows host validation.

## Capabilities

### New Capabilities
- `core-contract-testing`: local TS↔Go contract harness for the core process
  HTTP/action surface, decrypted payload equality, lifecycle scenarios, and
  interface inventory.

### Modified Capabilities
- None.

## Impact

- New harness under `scripts/core-contract/`; no production code change.
- Reuses `scripts/parity` stack, seed snapshot, core auth token helper, and
  nginx request-body recording.
- Adds scenario fixtures and a coverage report document.
- Local Docker/Node/Go required; CI remains opt-in.
