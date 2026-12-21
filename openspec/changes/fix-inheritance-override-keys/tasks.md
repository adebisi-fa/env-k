# Tasks

## 1. Inheritance module

- [x] 1.1 Add `coreproc/server/inheritance.go` with `inheritedBaseIDs`, `overrideSnapshots`, `ensureOverrideKey`, `wrapOverrideKey`, and `sealOverrideSnapshot`, validating base ids as non-branch siblings. Verify with a unit test covering direct inheritance, chained inheritance, undefined, and empty base values.
- [x] 1.2 Add `inheritance_test.go` cases for a missing key (minted once, reused on a second call) and for a base environment that does not define a referenced key (omitted from the snapshot).

## 2. Commit keys half

- [x] 2.1 Extend `commitEnvs` to build and send `keys.users` for every committed environment using existing part keys. Verify the API payload in a unit test has the user entry for an active device.
- [x] 2.2 Add keyable-parent distribution for local and server keys and connected block environments, with the signed trust chain when any keyable parent is present. Verify the payload contains `keyableParents`/`blockKeyableParents` entries and `encryptedByTrustChain`.
- [x] 2.3 Add a required wrap helper for override keys that errors on an empty key with the composite path, keeping other part wraps optional. Verify with a unit test that an empty override key aborts the commit.

## 3. Base commit refresh

- [x] 3.1 When committing an environment, refresh each sibling that references it: resolve the snapshot, ensure its key, and include the sibling's override blob and key rows in the same payload. Verify with a test where committing Production updates Development's override blob and keys.
- [x] 3.2 Confirm the existing single-environment commit still writes only that environment's parts when no sibling references it (no extra blobs in the payload).

## 4. Repair command

- [x] 4.1 Add the `--repair-inheritance` flag and `--dry-run` to `envk commit`, requiring explicit app and environment arguments, refusing environments with no inherited cells.
- [x] 4.2 Force the target environment into the commit set with no pending edits; write unchanged env/meta/inherits, a changeset with empty actions and the repair message, and a fresh snapshot plus key per referenced base. Verify the payload has the env blob and changeset (timestamp bump path) and that a second run is idempotent.
- [x] 4.3 Implement the dry-run report (per base environment: key present/missing, each key resolved or omitted) and verify it makes no API call.

## 5. Server and end-to-end coverage

- [x] 5.1 Add inheritance coverage to `public/app/server/internal/blob` and `internal/fetch` proving a stored override key and blob appear in the fetch response. Verify `go test ./...` passes in `public/app/server`.
- [x] 5.2 Run `go test ./...` in `public/app/client/cli`, then perform the OSCOED Services dry-run, repair, `/fetch` override check, and `envk-source` key check. Record the result in the change.

  Result (2026-12-21): CLI and server suites pass. Dry-run reported Development -> Production (`keyState: existing`) with `MONGO_URL`, `MYSQL_DB_PASSWORD`, `MYSQL_DB_USERNAME` resolved. The repair wrote the override part; `/fetch` for the app envkey then returned `inheritanceOverrides: {2cf1fea5-...}`, and `envk-source` returned all three variables with values matching Production. A second dry-run stayed green.

- [x] 5.3 Cross-build the CLI for linux/darwin/windows (amd64/arm64) to confirm the change adds no platform-specific code. Verify with `GOOS=... GOARCH=... go build`.

## Workflow follow-up

- Archive the change once review is complete.
- Release the CLI and bump the desktop sidecar; no server migration is required.
