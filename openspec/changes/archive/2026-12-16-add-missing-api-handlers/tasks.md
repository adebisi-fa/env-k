# Tasks

## 1. Shared plumbing and inventory guard

- [x] 1.1 Extend graph-action results/context to carry TS side effects (`updatedGeneratedEnvkeyIds`, `clearEnvkeySockets`) and apply them after commit in `server.handleAction`/`socket`; verify with focused unit tests for delete-environment, delete-server, and revoke-key side-effect plumbing.
- [x] 1.2 Add a server test that parses TS shared/community/fetch handler registrations and compares them against Go route names (with `BULK_GRAPH_ACTION` explicitly allowed); verify it fails on a synthetic missing handler and passes after registration.
- [x] 1.3 Port the missing graph authorization helpers (`canDeleteEnvironment`, variable-group create/delete, `canDeleteServer`, `canRevokeKey`, trusted-user-pubkey revocation) into `internal/graph`; verify with unit tests against owner, allowed, and denied roles.

## 2. Environment handlers

- [x] 2.1 Implement `DELETE_ENVIRONMENT` in `internal/envs` (authorization, graph deletion, hard-delete env/changeset blob and encrypted-key scopes, envkey socket/count side effects); verify with unit/integration tests for allowed delete, denied delete, and transaction-item cleanup.
- [x] 2.2 Implement `UPDATE_ENVIRONMENT_SETTINGS` in `internal/envs` (app vs block permission, non-sub only, settings/`updatedAt` update); verify with tests for app env, block env, sub-env rejection, and denied role.
- [x] 2.3 Implement `CREATE_VARIABLE_GROUP` and `DELETE_VARIABLE_GROUP` in `internal/envs` with TS create/delete permission checks and graph diffs; verify with tests for authorized create/delete and unauthorized rejection.

## 3. Keyable lifecycle handlers

- [x] 3.1 Implement `DELETE_SERVER` in `internal/envs` (server authorization, graph deletion, active generated-envkey `envkey|<idPart>` hard-delete scope, envkey socket clear); verify with tests with and without an active generated envkey plus denied role.
- [x] 3.2 Implement `REVOKE_KEY` in `internal/envs` (authorization, generated-envkey deletion, hard-delete scope, envkey socket clear, log targets); verify with tests for allowed revoke, already-deleted/missing key, and denied role.

## 4. Trusted-root and revocation handlers

- [x] 4.1 Add `internal/trust` with a shared `UpdateTrustedRoot` helper mirroring TS replacement lookup, processed/deleted checks, per-target `processedAtById` updates, soft-delete when all processed, target `signedTrustedRoot`/`trustedRootUpdatedAt` write, and 404/400 errors; verify with unit/integration tests for success, missing replacement, already processed, and multi-target completion.
- [x] 4.2 Implement `UPDATE_TRUSTED_ROOT_PUBKEY` in `internal/trust` using the shared helper; verify authenticated device and CLI-user updates with tests and a denied/missing-replacement error test.
- [x] 4.3 Implement `REVOKE_TRUSTED_PUBKEYS` in `internal/trust` (re-signed pubkeys, target deletion and replacement request deletion, root trust-chain requirement, orphaned-local cleanup); verify with graph-action tests for allowed revocation, root replacement requirements, and denied role.
- [x] 4.4 Implement unauthenticated `ENVKEY_FETCH_UPDATE_TRUSTED_ROOT_PUBKEY` in `internal/fetch` using `trust.UpdateTrustedRoot`, generated-envkey lookup, and detached signature verification over the TS signed field order; verify with tests for valid signature success, invalid signature 401, missing envkey 404, and replacement processing.

## 5. Re-encryption, community upgrades, and direct fetch action

- [x] 5.1 Implement `REENCRYPT_ENVS` in `internal/envs` (clear environment and local re-encryption markers, timestamps, env-params through the existing blob path); verify with tests for re-encrypted environment/local flags and auth failure leaving state unchanged.
- [x] 5.2 Register `UPGRADE_SELF_HOSTED` and `UPGRADE_SELF_HOSTED_FORCE_CLEAR` as authenticated community graph actions returning 400 `invalid action`; verify with tests for authenticated 400 and unauthenticated 401.
- [x] 5.3 Extract the existing `/fetch` lookup/validation/response/logging path into `internal/fetch` and register `POST /action FETCH_ENVKEY`; verify both `GET`/`HEAD /fetch` and direct action dispatch with tests for active envkey, HEAD, malformed/missing id, IP denial, and hash mismatch.
- [x] 5.4 Register all new handlers in `public/app/server/main.go` (`graphActions` and non-graph `routes` with correct authentication flags) and verify the route inventory test reports zero missing TS handlers.

## 6. Integration verification

- [x] 6.1 Run `go test ./...` in `public/app/server` and verify all existing and new tests pass.
- [x] 6.2 Run the live-MySQL integration checks (`DB_INTEGRATION=1` with local `DATABASE_*`) for the new handler paths and verify trusted-root, env deletion/key cleanup, and re-encryption rows round-trip correctly.
- [x] 6.3 Build the server binary with `scripts/release/build_server.sh` (or `go build` for local verification) and verify `/health`, `/db-health`, and representative new action routes return expected responses (not unregistered 404).

## Workflow follow-up

- Run `openspec validate add-missing-api-handlers --strict` after implementation.
- Archive the change once implementation and verification are complete.
