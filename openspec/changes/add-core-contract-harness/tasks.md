# Tasks

## 1. Harness foundation

- [x] 1.1 Add `scripts/core-contract/` with `README.md`, `run.sh`, `runner.js`, and sandbox auth helpers; verify `runner.js --help` and shell syntax.
- [x] 1.2 Add scenario loading and `$app`/`$env`/`$var` context resolution from `/state`; verify with a read-only scenario against a local core.
- [x] 1.3 Add transcript recording (action result, `/state` projection, API capture path) and deterministic output ordering.

## 2. Decrypted capture and comparison

- [x] 2.1 Add `decrypt_capture.js` that unwraps user-device keys and decrypts env/meta/inherits/changeset/locals blobs with fixture keys.
- [x] 2.2 Add `normalize.js` and `compare.js` for symbolic keys, ids, timestamps, and readable diffs; unit-test with two synthetic payloads.
- [ ] 2.3 Wire nginx request-body recording into `run.sh` using a copy of the proxy config; verify one TS/Go action pair records and diffs.

## 3. TS/Go orchestration

- [ ] 3.1 Run the frozen TS core in a Docker sandbox, seed the sandbox account, and capture one read-only scenario.
- [ ] 3.2 Run the Go core on host with sandbox HOME and `ENVK_CORE_PROC_*` ports; assert it can use the copied TS config.
- [ ] 3.3 `run.sh --tier=1` performs reset → TS run → reset → Go run → compare and exits non-zero on any diff.

## 4. Tier 1 scenarios

- [ ] 4.1 `env-lifecycle` scenario: set → commit → read, update, delete → commit → read; assert no meta tombstone.
- [ ] 4.2 `locals` scenario: local set → commit → fetch, delete → commit → fetch; assert base returns.
- [ ] 4.3 `inheritance` scenario: set inherit → commit → fetch, base update → commit → sibling refresh, repair → fetch.
- [ ] 4.4 `pending-reset-revert` scenario: pending list, reset, revert, version read.

## 5. Inventory and docs

- [x] 5.1 Add `inventory.js` extracting TS actions, Go tables, routes, and WS types; emit `coverage.json` and a markdown report; fail on unclassified entries.
- [ ] 5.2 Document local usage, tiers, fixture keys, and known limits in `scripts/core-contract/README.md`; verify commands run as written.
- [ ] 5.3 Run `node --test scripts/core-contract/*.test.js` and the local Tier 1 suite; record results.

## Workflow follow-up

- Archive the change after review.
- Optional: add a manual CI workflow calling `run.sh --tier=all`.
