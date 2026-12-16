# Design

## Context

See `proposal.md`. The Go server dispatches through `main.go` route maps and treats graph actions as `graphaction.Handler`s operating on an org graph plus `db.ObjectTransactionItems`. TS registers the missing handlers in `public/app/api/shared/src/api_handlers/{envs,keyable_parents,crypto}.ts`, `public/app/api/shared/src/fetch_handlers/fetch.ts`, and `public/app/api/community/src/api_handlers/upgrades.ts`. The server binary is platform-neutral and cross-built for Linux, macOS, and Windows; this change adds no OS-specific code.

## Goals / Non-Goals

**Goals:**
- Match TS routing, authentication, authorization, response bodies, error codes, transaction effects, and socket notifications for every missing handler.
- Reuse existing Go graph/blob/db/fetch primitives and keep all behavior testable without duplicating TS logic.
- Add an inventory regression check so future TS handler registrations cannot silently drift.

**Non-Goals:**
- Implement cloud-only actions that have no shared/community TS handler.
- Change UI, TS core, SDKs, database schema, or release tooling.
- Change behavior of handlers already routed by Go.

## Decisions

- **Graph authorization**: port the missing TS authorizer checks into `internal/graph` (`canDeleteEnvironment`, variable-group create/delete, `canDeleteServer`, `canRevokeKey`, trusted-pubkey revocation) and call them from graphaction handlers, returning 403 on denial. Reuse existing environment/app permissions rather than approximating with broader permissions.
- **Env and keyable handlers**: add `DELETE_ENVIRONMENT`, `UPDATE_ENVIRONMENT_SETTINGS`, `CREATE_VARIABLE_GROUP`, and `DELETE_VARIABLE_GROUP` to `internal/envs`; add `DELETE_SERVER` and `REVOKE_KEY` beside the existing keyable-parent handlers (`internal/envs/create_server.go` or a new `keyable_parents.go`). Use `graph.DeleteGraphObjects`, `envLogTargets`, and `db.ObjectTransactionItems.HardDeleteScopes` for `envkey|<idPart>` cleanup, matching TS's graph deletion producers.
- **Hard-delete and socket side effects**: extend `graphaction.Result` / `api.Context` with the missing TS graph-result side effects (`updatedGeneratedEnvkeyIds`, `clearEnvkeySockets`; and environment blob/key hard-delete scopes where needed), then have `server.handleAction` and `internal/socket` apply them after commit. Existing device socket broadcast stays unchanged; envkey socket clears use the same generated-envkey identity as TS.
- **Trusted-root processing**: add a shared `internal/trust` helper mirroring TS `models/crypto.ts::updateTrustedRoot` (load replacement rows, reject missing/deleted/already-processed targets, update `processedAtById`, soft-delete fully processed replacements, write target `signedTrustedRoot`/`trustedRootUpdatedAt`). Use it from `UPDATE_TRUSTED_ROOT_PUBKEY` and from the unauthenticated `ENVKEY_FETCH_UPDATE_TRUSTED_ROOT_PUBKEY` handler, which verifies the detached signature against the generated envkey's signing pubkey and signed field order before calling the helper.
- **Trusted-pubkey revocation**: implement `REVOKE_TRUSTED_PUBKEYS` in `internal/trust` as a graph action using the ported TS producer: re-sign supplied pubkeys, delete target devices/CLI users and replacement requests, enforce root trust-chain requirements, and apply `ClearOrphanedLocals`.
- **Re-encryption**: implement `REENCRYPT_ENVS` in `internal/envs` as a graph action that clears environment `reencryptionRequiredAt` and per-user local re-encryption flags, updates timestamps, and applies env params through the existing `blob.ActionEnvParamsItems` path used by `UPDATE_ENVS`.
- **Fetch actions**: move the core of `handleFetch` into a reusable `internal/fetch` action path so `POST /action FETCH_ENVKEY` and `GET`/`HEAD /fetch` share lookup, validation, response shaping, and logging. Keep existing GET/HEAD status and body behavior unchanged. Put `ENVKEY_FETCH_UPDATE_TRUSTED_ROOT_PUBKEY` in `internal/fetch` using the shared `internal/trust` helper.
- **Community upgrade stubs**: register `UPGRADE_SELF_HOSTED` and `UPGRADE_SELF_HOSTED_FORCE_CLEAR` as authenticated graph actions that return `api.Err("invalid action", 400)`. A small `internal/upgrades` handler pair avoids pretending community supports upgrades while matching TS's post-auth 400.
- **Inventory guard**: add a Go test that extracts `type: Api.ActionType.*` registrations from the shared/community TS handler directories and compares them to the registered Go route names, failing when a TS handler lacks a Go route or a non-TS route is accidentally dropped. Keep `BULK_GRAPH_ACTION` as the explicit special case.

## Risks / Trade-offs

- [Socket/hard-delete side effects are easy to miss] → Port TS graphHandlerResult fields explicitly and cover delete-environment, delete-server, and revoke-key with transaction-item and socket assertions.
- [Trusted-root replacement matching is security-sensitive] → Share one helper for both update entrypoints, preserve per-target `processedAtById` checks and error codes, and add integration tests for success/missing/already-processed/invalid-signature paths.
- [Fetch logic divergence between `/fetch` and `POST /action`] → Use one implementation path for lookup/response/logging and regression tests comparing both entrypoints.
- [Future TS handler drift] → Add the route inventory test against TS registration files and run it in server CI/release tests.
- [No cross-platform-specific behavior] → Keep all changes in portable Go code and rely on existing cross-platform server build/smoke matrix.
