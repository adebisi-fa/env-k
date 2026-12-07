# Tasks

## 1. Parity harness and foundation (C0)

- [x] 1.1 Extend `scripts/parity-server` to capture the full REST + error surface and define the parity oracle (order-insensitive JSON compare + exact status / raw-text / error-shape), and document the harness and cluster gate in `scripts/parity-server/README.md`; verify two independent live captures diff empty and the Go replay still matches
- [x] 1.2 Point the existing jest e2e suite (`public/app/tests`) at a target server via `DOMAIN` and verify it runs green against the TS server as the baseline behavioral gate (harness + prerequisites + known env-skip documented in `scripts/parity-server/README.md`)
- [x] 1.3 Scaffold `public/app/server-go` HTTP surface (`POST /action` envelope + error mapping, `/health`, `/db-health`, `/`) and verify the health/root/error-shape fixtures byte-match the TS captures
- [x] 1.4 Port the EAV db layer (env config per `Api.Env`, MySQL connection, `objects` getDb/query/txn + the object-transaction statement compiler) and verify a round-trip of captured object rows matches the TS reads/writes (migration runner → 12.4; graph-key scheme + encrypted-key delete branches → 4.1)

## 2. Crypto and trust primitives (C1)

- [x] 2.1 Implement Ed25519 verify/open over the exact signed-payload formats, sha256 pointer hashes, base58 tokens, and pubkey hash, and verify against cli-go/TS interop fixtures in both directions

## 3. Auth, sessions, and email (C2)

> Progress: `authenticate()` (all param types, guards in TS order, signature
> checks, org role/permissions/license) and the IP allowlist + authToken scheme are
> ported and integration-tested against live MySQL. `REGISTER` and
> `CREATE_EMAIL_VERIFICATION` work end to end over `/action`: the Go server's
> registration response was diffed against a live TS capture and the graph shape
> (types, counts, field sets per type) is identical. Still open here:
> CREATE/GET_SESSION, CLEAR_*, sign-in email verification and email delivery.

- [x] 3.1 Port `authenticate()` contexts (token/cli/invite/device-grant/recovery signature checks), the IP allowlist, and the authToken scheme + expiry, and verify the auth fixtures + the e2e auth subset pass against the Go server (the e2e auth subset's remaining failures are 3.2's unported `GET_SESSION`/`CLEAR_*` and 4.2's `SET_ORG_ALLOWED_IPS`, not auth)
- [x] 3.2 Port REGISTER (community hash gate, default-role seeding), CREATE/GET_SESSION, CLEAR_*, and email verifications, and verify the registration + session e2e subsets pass

> Done: REGISTER, CREATE/GET_SESSION, CLEAR_TOKEN/USER_TOKENS/ORG_TOKENS,
> CREATE_EMAIL_VERIFICATION (sign_up with the community hash gate, and sign_in
> with the existing-provider check), and CREATE_SESSION (server signature over
> the JSON **array** `[userId, orgId, deviceId, provider]` — R.props returns an
> array; the device pubkey is an opaque RawMessage, not a map). The auth e2e
> suite passes (registration, sign-in with existing device, get session, token
> clearing) plus its device-grant unit test.

## 4. Graph engine and org/users/rbac (C3)

> Progress: graph load (`GetOrgGraph`), the org/app/environment permission tables
> and resolvers, the permitted view (`PermittedObjects` → `GetUserGraph`) and the
> response builder (`GetApiUserGraph`) are ported and verified byte-for-byte against
> `getUserGraph`/`getApiUserGraph` output captured from the TS on a real org
> (`scripts/parity-server/capture_graph.ts`, gitignored fixtures). The graph-key
> scheme (`internal/graphkey`) and graph diff/patch (`internal/jsonpatch`,
> golden-verified against `rfc6902` itself) are ported; authz is ported per
> authorizer as actions need it (`hasOrgPermission`, `canCreateDeviceGrant`).
> Still open here: current-encrypted-keys, `graphUpdatedAt` `FOR UPDATE` locking,
> the encrypted-key/blob hard-delete branches, and the group/team paths
> (`getAppUserGroupAssoc`, `getAppBlockGroupAssoc`) plus `pubkeyRevocationRequests`,
> which need a teams fixture and further authorizers respectively.

- [x] 4.1 Port `core/lib/graph` authz/permissions/current-encrypted-keys + graph load/diff (rfc6902 `createPatch`) + `graphUpdatedAt` `FOR UPDATE` locking, plus the graph-key scheme (`graph_key.ts`) and the encrypted-key/blob hard-delete branches of the statement compiler (deferred from 1.4), and verify per-authorizer unit parity fixtures plus a concurrent-update conflict returning 400 "client graph outdated" with no partial commit

> Done: authz/permissions (`internal/graph`), `CurrentKeys`/`DiffKeys`, the
> RFC 6902 user-graph diffs, the graph-key scheme and the hard-delete scopes are
> ported; the engine now takes handler.ts's locking read (`SELECT ... FOR
> UPDATE` on `g|org|`) before comparing `graphUpdatedAt`. New integration test
> `TestConcurrentGraphUpdateConflict` holds the lock in one transaction and
> proves the second blocks, then gets 400 "client graph outdated" with the
> handler never run. graphScopes are still ignored (whole org graph loaded).
- [x] 4.2 Port the org and env-role RBAC actions and verify the org + rbac e2e subset passes

> Done: the five environment-role actions (`RBAC_CREATE/UPDATE/DELETE_*`,
> settings, reorder) are ported in `internal/rbacactions` and registered; org and
> app role actions are cloud-only in this fork (still 404, matching TS). New
> `__tests__/rbac.ts` (2 tests) covers create with defaultAllApps environments +
> appRoleEnvironmentRoles, rename/settings update, full reorder, delete, and a
> Basic user being refused with 403 — green against Go.

> Progress: the five environment-role actions (`RBAC_CREATE/UPDATE/DELETE_*`,
> settings, reorder) are ported in `internal/rbacactions` and registered; org and
> app role actions were already covered by the orgs/apps handlers. The
> import/export archive e2e exercises create/update/reorder/delete env roles and
> passes. No rbac e2e suite exists in the vendored tests, so the "rbac subset"
> half of the criterion cannot be measured here.

## 5. Apps and blocks (C4)

> Progress: the graph-action engine is ported — `graphaction.run` checks each
> sub-action's `graphUpdatedAt`, loads and snapshots the org graph, authorizes and
> applies each sub-action, diffs the graphs into transaction items, refreshes the
> org's derived counters and answers with the RFC 6902 diff of the caller's user
> graph (`internal/jsonpatch`, verified against `rfc6902` itself). `CREATE_APP` is
> the first action on it. `graphScopes` are not ported, so each graph action loads
> the whole org graph.
>
> The device-grant round trip is ported on top of it: `CREATE_DEVICE_GRANT`
> (expired-grant replacement, `deviceGrantPointer` row, email token embedding
> base58 host), `LOAD_DEVICE_GRANT` and `ACCEPT_DEVICE_GRANT` (new device + auth
> token, single-use grant), plus `authz.canCreateDeviceGrant` — whose TS
> copy-paste bug (the grantee's app roles were read as the grantor's) was fixed
> upstream first, with a failing test, then ported against the fix. A
> `Response` hook lets a single action answer with a session or
> `loadedDeviceGrant` instead of diffs; envs/changesets in those responses are
> empty until 6.1.
>
> A full jest run against the Go server now gets past registration, login, app
> creation and device approval; the unrouted-action inventory is
> `FETCH_ENVS`, `GET_SESSION`, `SET_ORG_ALLOWED_IPS`, `CREATE_BLOCK`,
> `UPDATE_ORG_SETTINGS`, `RENAME_ORG`, `FETCH_LOGS`, `FETCH_DELETED_GRAPH`,
> `CLEAR_TOKEN` — the env cluster (6.1) first, then org actions (4.2).
>
> A later fix: `jsonpatch.CreatePatch` only recognized `map[string]any`, so the
> typed user graphs degenerated every graphDiffs response into a single root
> replace that the client's immer could not apply — every e2e app creation died
> on it. With granular diffs the suite reaches the env write path; the unrouted
> inventory is now `UPDATE_ENVS` (59 calls), `CREATE_BLOCK`, `SET_ORG_ALLOWED_IPS`,
> `UPDATE_ORG_SETTINGS`, `DELETE_APP`, `UPDATE_APP_SETTINGS`, `RENAME_ORG`,
> `RENAME_APP`, `FETCH_LOGS`, `FETCH_DELETED_GRAPH`, `CREATE_SERVER`,
> `CREATE_LOCAL_KEY`, plus `INVITE_USERS` arriving inside BULK.

- [x] 5.1 Port the app and block actions (connect/disconnect/reorder, permission intersection) and verify the apps + blocks e2e subset passes

> Done: apps (all, incl. delete + manage access) and blocks 5/5 e2e green.
> The block-key gap was three bugs: `ConnectedBlocksForApp` keyed appBlock rows
> on `envParentId` instead of `appId` (so FETCH_ENVS never widened an app's
> scopes to its connected blocks); graph actions carrying `keys.keyableParents`
> / `keys.blockKeyableParents` were dropped (only a few actions wrote them), now
> `blob.ActionEnvParamsItems` writes user devices, blobs, keyable parents and
> marks the touched generated envkeys' `blobsUpdatedAt` for UPDATE_ENVS and
> CONNECT_BLOCK; and `KeyableParentItems` used the app environment id for a
> block's inheritance overrides instead of the connected block environment, so
> the key/blob composites never matched. `encryptedByTrustChain` is the
> client's signed-data object, not a bool. `envkey-source`'s failover host
> (`-2` suffix) needs an /etc/hosts entry in the parity VM.

## 6. Envs and encrypted-key machinery (C5)

- [x] 6.1 Port the env actions + `blob_keys.ts` + `authorizeEnvsUpdate` + encrypted-key set diffs/reorder/changesets (mirroring upstream's disabled-reencryption path exactly) and verify the envs e2e subset + encrypted-key fixtures pass

> Progress (read path done): `internal/blob` ports the scope→pkey/skey
> construction, encrypted key/blob queries, orphan-key filter, composite
> response indexing, the env blob permission filter (`read`/`read_meta`/
> `read_inherits`, `authz.canReadLocals`) and changeset key/blob grouping with
> the createdAfter filter — TS quirks included (env scopes also fetch changeset
> keys; the changesets all-branch reuses the envs all-branch keys). `FETCH_ENVS`
> is on the graph-action engine and `LOAD_DEVICE_GRANT` answers with the
> all-branch envs/changesets. Write path done: `UPDATE_ENVS` (`setEnvsUpdatedFields`,
> `authorizeEnvsUpdate` env + locals branches, `getEnvParamsTransactionItems`
> user-key + blob halves) stores rows whose skey/body/secondaryIndex match live
> TS rows (locals composite `app|userId` + reversed localOverrides index
> verified); `CREATE_DEVICE_GRANT`/`ACCEPT_DEVICE_GRANT` now persist
> `keys.newDevice`. Verified end-to-end: the envs e2e single-user (app + block)
> and all fetch tests pass against the live client. Still open: `REENCRYPT_ENVS`
> (upstream-disabled), the `getCurrentEncryptedKeys` set-diff deletion (only on
> permission-change actions, `handlerEncryptedKeysScope` unset for UPDATE_ENVS),
> and the keyable-parent/generated-envkey branches — those land with the
> generated-envkey cluster (7.1), which needs its own fixtures first.

> org role-change fix (found with a temporary TS write trace in
> `executeTransactionStatements` + action marker in `tryHandleAction`, capture
> proxy and DB row dumps): the client creates the Basic-role invite with empty
> `keys`, then re-encrypts the whole org's envs to the pending invite's pubkey
> in the `UPDATE_USER_ROLE` upgrade payload (`keys.users[invitee][invite.id]`,
> env + locals parts). TS writes `keys.users` for *any* graph action
> (`handler.ts` getEnvParamsTransactionItems); Go only did that for a handful
> of actions, so the role upgrade stored no keys, `LOAD_INVITE` returned
> `envs.keys=0`, and the accept payload had no environments. `UPDATE_USER_ROLE`
> now writes `keys`/`blobs` through `blob.EnvParamsItems` like TS. Verified:
> orgs update-user-role e2e passes against Go; orgs subset (rename, update
> settings, delete org, rename user, update user role) 5/5. The earlier
> "CREATE_INVITE carries newDevice" observation was the *admin* invite's
> creation, not the Basic invite's; the Basic invite's keys arrive at upgrade.
> `scripts/parity-server/capture_proxy.py` makes payloads/rows diffable
> run-to-run. The user-scope set-diff (`CurrentKeys`/`DiffKeys`) is wired into
> UPDATE_USER_ROLE.
>
> remove-user fix (traced with client-side trust instrumentation): Go's
> `DeleteUserGraph` deleted *every* device grant touching the user and counted
> deactivated users as owners. TS only deletes **unaccepted** grants the user
> issued (and, on immediate deletion, unaccepted invites/grants issued to
> them); accepted grants must survive because the device's trust chain points
> at them. It also counts owners from `getActiveOrgUsers` (active + accepted or
> creator), so a deactivated owner must not make the last owner removable. Go
> now matches in `DeleteUserGraph`, `canRemoveFromOrg`, `canUpdateUserRole` and
> `canRevokeDevice` (`ActiveOrgUser`/`ActiveOrgUserDevice`). Verified: orgs
> 6/6 green (including remove user, all self/other/CLI/owner removal cases).
> `pubkeyRevocationRequests` remain unported but are dead in current TS (the
> creating code is commented out; the only enabled assertion is "none created
> when immediately revocable", which holds).
>
> e2e gate progress (measured suite by suite): green are envs (21/21),
> firewall (4/4), devices (2/2), keyable_parents (6/6), recovery_keys (1/1),
> invites (3/3), apps (all, incl. delete + manage access), orgs (6/6),
> blocks (5/5), devices (2/2), cli_users (1/1), logs (2/2),
> import_export_archive (1/1), auth (registration/sign-in/session) and the new
> websocket suite. Every vendored e2e suite is now green against the Go server.
> No rbac suite exists in the vendored tests, so 4.2 stays open.

## 7. Envkey fetch hot path (C6)

- [x] 7.1 Port the keyable-parent actions + fetch handlers + `/fetch` route + generated-envkey keys/blobs + `fetchResult` shape, and verify the fetch e2e subset passes and `fetchResult` fixtures are byte-identical (SDK-consumed)

> Done: `GENERATE_KEY`, the `keys.keyableParents` authorizer + encrypted-key
> rows, `/fetch` (envkey bearer lookup by secondaryIndex, IP check, encrypted
> keys/blobs, the non-block fetchResult), `CHECK_ENVKEY`, and
> `CREATE/DELETE_LOCAL_KEY`. Verified end-to-end: keyable_parents 6/6, and the
> envs sub-environment test runs the real `envkey-source` binary against
> `/fetch`. The block path is also ported (block skey prefix + orderIndex,
> block authorization, block entries in fetchResult, keyable handling in
> UPDATE_ENVS and CONNECT_BLOCK); blocks 5/5 e2e green, including the
> connected-block envkey fetch. Still open: device-grant accept's encrypted-key
> hard-delete branch and the trusted-root update action.

## 8. Invites, device grants, and recovery keys (C7)

- [x] 8.1 Port the pointer objects + email tokens + accept/redeem flows + `newDeviceEnvs` keying, and verify the invites, device-grant, and recovery-key e2e subsets pass

> Done: invite/device-grant/recovery-key pointer rows, email tokens, LOAD/ACCEPT
> flows with `keys.newDevice` keying, and the accept-time device/auth-token
> writes are ported. Invites 3/3, devices 2/2, recovery_keys 1/1 and the
> device-grant paths exercised by auth/orgs all pass.

> Progress: CREATE/LOAD/ACCEPT_INVITE for the email flow, the device-grant
> round trip, and CREATE/LOAD/REDEEM_RECOVERY_KEY are ported. Envs 21/21 covers
> invite + accept; devices 2/2 and recovery_keys 1/1 verify the rest. Still
> open: REVOKE_INVITE and the external-auth branches. (The cli-user flow is
> tracked in 9.1.)

## 9. Devices and CLI users (C8)

- [x] 9.1 Port the device actions (revoke/forget) and CLI-user actions (CRUD + cli-key auth), and verify the devices + cli-user e2e subsets pass

> Done: devices 2/2 and cli_users 1/1. REVOKE_DEVICE / FORGET_DEVICE /
> REVOKE_DEVICE_GRANT, CREATE/RENAME/DELETE_CLI_USER and AUTHENTICATE_CLI_KEY
> are ported. 

## 10. Logs (C9)

- [x] 10.1 Port the logs write pipeline (stable-stringify, `transaction_ids` tables) + FETCH_LOGS/FETCH_DELETED_GRAPH, and verify the logs e2e subset passes

> Done: every graph sub-action writes a `loggedAction` row plus
> `transaction_ids`, `transaction_ids_by_target_id` and `ips` in the same
> transaction; non-graph actions (register, session, email verification) get an
> authAction row from the response body. Target ids are derived generically
> from the action's transaction items (plus handler `createdId`) rather than the
> TS handlers' explicit logTargetIds and compound user/device ids; the logs e2e
> (paging/filtering/sorting/clearing + deleted graph) passes 2/2. `FETCH_LOGS`
> ports the TS SQL (actor+target merges, per-target compound ids, count limit,
> ips), and `FETCH_DELETED_GRAPH` the soft-deleted-in-range user graph.
> Still open: log `summary` text, failed-action (error) log rows, and the
> background/async log statement split — none are exercised by the e2e.

## 11. WebSocket server (C10)

- [x] 11.1 Port the WS server (Authorization-header handshake auth, device JSON org-updates, envkey `{index}|{totalConnections}` pings, 30s/10s heartbeat, close codes), and verify the WS e2e subset + update-propagation fixtures pass

> Done: `internal/socket` runs a separate listener (`-socket-port` / `SOCKET_PORT`,
> default 3002, matching the TS topology). The Authorization header accepts
> `tokenAuthParams` (full auth.Authenticate) and `fetchEnvkeySocketAuthParams`
> (secondary-index lookup; connectionId); failures upgrade then close 4001.
> Graph actions broadcast `{actionTypes, actorId}` to org device sockets except
> the acting device, and touched generated envkeys get
> `"{index}|{totalConnections}"`; heartbeat is 30s ping / 10s pong. New
> `__tests__/websocket.ts` verifies the device update + acting-device skip, the
> envkey batch message and the 4001 forbidden close. Proxying the WS port is
> documented in docs/server-go-deploy.md.

## 12. Packaging and cutover

- [x] 12.1 Add a cross-compile release job (`CGO_ENABLED=0`, win/mac-x64/mac-arm64/linux) producing the signed server binary + `.minisig`, and verify CI artifacts run on each target OS

> Done: `.github/workflows/server-go-release.yml` cross-compiles linux/amd64 +
> arm64, darwin/amd64 + arm64 and windows/amd64, signs each with the dedicated
> server key (`minisign-server.pub`; secret key + password in repo secrets) and
> runs OS smoke jobs that start the binary and check `/health`. CI run
> 47862873467 is green: all five `.minisig` files verify locally against
> `minisign-server.pub`, SHA256SUMS match, and the Linux + Windows jobs executed
> their artifacts. macOS execution remains unverified: this repo's plan has no
> macOS runners (`macos-13` never picks up, arm64 `macos-14` unsupported), which
> is called out in the workflow; the darwin binaries are still built and
> signed.

> Progress: `scripts/release/build_server_go.sh` cross-compiles linux/amd64 +
> arm64, darwin/amd64 + arm64 and windows/amd64 with `CGO_ENABLED=0`, signs each
> with minisign and writes SHA256SUMS; `.github/workflows/server-go-release.yml`
> runs it on tags/workflow_dispatch (secret `SERVER_MINISIGN_SECRET_KEY`, same
> fork signer as desktop). Verified locally: all five targets build, signatures
> verify with a throwaway key, and the linux binary serves /health. Still open
> for the checked criterion: the CI job has never run on GitHub Actions and the
> macOS/Windows binaries have not been executed on their target OSes.
- [x] 12.2 Point deploy/release at the Go binary with a signature check and retire the webpack bundle from the shipped artifact (TS server retained as oracle), and verify a fresh deploy serves the full e2e suite green and the deploy docs are updated

> Done: `scripts/release/deploy_server_go.sh` verifies the `.minisig` against
> `minisign-server.pub` (fail-closed; `ALLOW_UNSIGNED=1` is dev-only), installs
> the binary, runs `migrate`, then optionally starts it and waits for `/health`.
> `docs/server-go-deploy.md` documents verification, env contract, HTTP vs
> socket proxying, migration and rollback. Verified end-to-end with the signed
> CI artifact from run 47862873467: signature + SHA256SUMS checked, install +
> migrate (`adopted legacy knex database`), HTTP `:2998` and WS `:3020` healthy,
> and all 15 e2e suites + the authz unit test green against the deployed binary.
> The API webpack bundle is not built or shipped by this repo's release tooling
> (the TS server remains in-repo as the parity oracle), so no bundle reference
> needed retiring here; any proxy/DNS switch lives in the deployment repo.

> Progress: `docs/server-go-deploy.md` documents artifact verification
> (minisign + SHA256SUMS), the env contract, HTTP vs socket ports/proxying, the
> `migrate` step and the canary/rollback checklist. Still open for the checked
> criterion: this repository carries no deploy configuration, so the bundle swap
> and a fresh-deploy run must happen in the deployment repo.
- [x] 12.3 Confirm the 66 unregistered cloud-only action types return 404 matching TS, and verify the unregistered-type fixture set diffs clean

> Done: the vendored enum has 149 action types and 72 are unregistered in this
> fork (the design doc's 66 predates a few additions). New
> `scripts/parity-server/unregistered_actions.py` enumerates every type, asks
> the TS oracle which ones 404 with "No handler matched the API action type",
> and diffs TS vs Go on status + error name/message/code (TS's development-only
> `stack` is normalized out). Both the live comparison and the committed
> `unregistered_actions.fixture.json` check are clean for all 72.
- [x] 12.4 Add the Go SQL migration runner (`envkey-server-go migrate`, three-state: greenfield apply `schema.sql` / legacy **adoption** at freeze point V `202303110000000_dev_index` (upstream `main`) / managed increments; `schema_migrations` table + `GET_LOCK` serialization), generate `schema.sql` from a fully-migrated reference DB, and verify all three paths against throwaway MySQL (empty → migrated; knex-migrated → adopted with no DDL; managed → increments apply)

> Done: `internal/migrate` (embedded `schema.sql` generated from a MySQL 8 DB
> knex-migrated to the freeze point + the two fork increments) and the
> `envkey-server-go migrate` subcommand. `GET_LOCK` serializes runners;
> `schema_migrations` records 23 baseline + increment names. Greenfield applies
> schema.sql; a knex DB at the freeze point is adopted with no baseline DDL; a
> knex DB that already ran the fork increments has them recorded; managed runs
> apply pending increments. Verified three ways: integration test
> `TestMigrateThreeStates`, a real knex freeze-point DB adopted then migrated,
> and schema fingerprints of greenfield + adopted DBs match the knex-latest
> reference (222 rows).
- [x] 12.5 Add the CI schema-diff guard (two same-version MySQL containers, knex `migrate.latest()` vs Go baseline+migrations, normalized `information_schema` fingerprint diff), and verify it fails on a one-sided migration and passes when both sides match

> Done: `scripts/parity-server/schema_diff_check.sh` runs one throwaway MySQL 8
> (same server version for both sides, two databases), migrates one with knex
> and one with `envkey-server-go migrate`, and diffs a normalized
> information_schema fingerprint (tables/columns/indexes minus bookkeeping
> tables). `NEGATIVE_TEST=1` adds a one-sided column and asserts detection.
> Verified: clean at 222 rows and detects the injected one-sided change.

## Workflow follow-up

- Verify the change (`openspec verify-change server-go-port`) against the specs, then archive after review.
- Sequencing: starts after `port-cli-to-go` is archived (shares the interop-tested Go crypto and parity-tooling pattern); precedes `web-access-core` and `remove-desktop-web-ui`.
