# CLI/Core Parity and Release Audit — 2026-12-12

> Re-audited 2026-12-21 with a stricter test oracle. See
> [parity-reaudit-2026-12-21](parity-reaudit-2026-12-21.md): one "fixed" row
> (inheritance override keys) was incomplete, plus four more core gaps and two
> CLI partials. All core rows are code-complete after that pass.

## Scope

This audit compares the Go CLI/core process with the frozen TypeScript 2.5.0
CLI and core handlers. It covers the documented 58-case corpus, core-process
handlers, release workflows, and deployment evidence. Documented omissions stay
intentional unless the source comparison shows an accidental gap.

## Status

- **CLI corpus:** PASS — 58 cases, 235 files, zero diff
  ([CLI README](../public/app/client/cli/README.md#parity-gate)).
- **Go build/tests:** PASS — `env -u GOROOT go test ./...` and
  `env -u GOROOT go build ./...`.
- **P0 findings:** None verified.
- **High findings:** FIXED — all nine with regression tests.
- **Medium findings:** FIXED — all 18, including the session
  `upgradeCrypto-2.1.0` branch.
- **CLI P1/P2/P3 findings:** FIXED — all 15 with regression tests.
- **Recorded UI action surface:** PASS for 134 of 135 references. The remaining
  `SIGN_IN_PENDING_SELF_HOSTED` response is intentional and requires the
  unported `DEPLOY_SELF_HOSTED` flow
  ([port tasks](../openspec/changes/archive/2026-12-09-port-cli-to-go/tasks.md)).
- **Additional core action:** `AUTHENTICATE_CLI_KEY` is ported and stores
  verified CLI-key auth in `cliKeyAccounts`; the shipped CLI accepts
  `--cli-envkey`/`CLI_ENVKEY` through it. This path stays outside the frozen
  corpus, which runs with a user account.
- **Published artifacts:** VERIFIED — `cli-v2.8.3`, `server-v2.5.0`, and
  `web-ui-v1.0.8` are published. The CLI release has a successful workflow run
  and four signed target pairs.
- **Drop-in gate:** Linux PASS. macOS and Windows remain `PENDING-HOST`; static
  reasoning is not runtime validation
  ([drop-in gate](drop-in-gate.md#linux-result--pass)).

## Verified parity gaps

Severity uses **High** for security or default-mode functional impact and
**Medium** for bounded correctness or reliability drift. All High rows and 17
Medium rows below were fixed with regression tests in
`public/app/client/cli/internal/coreproc/server/highparity*_test.go` and
`mediumparity*_test.go`, `internal/cmd/*_parity_test.go`, and
`internal/coreproc/authz_logs_test.go`.

| Severity | Go location | TypeScript oracle | Scope and impact |
|---|---|---|---|
| **High** | `public/app/client/cli/internal/coreproc/server/trust.go:254-338`; graph-success paths such as `proxy.go:61-75` | `public/app/client/core_process/src/handler.ts:1142-1187`; `lib/trust/index.ts:460-504` | Go merges new graphs and verifies the current keyable, but does not clear revoked/outdated trusted session pubkeys or process queued root replacements. A revoked device/session can remain trusted for future key wrapping, and root replacement state can remain stale. Scope is graph/keyable updates. |
| **High** | `public/app/client/cli/internal/coreproc/server/trust.go:182-196` | `public/app/client/core_process/src/lib/trust/index.ts:184-213` | Go marks an `orgUserDevice` root only when `approvedByType == "creator"` and ignores `isRoot: true`. Root keyables can therefore enter the trust chain as ordinary devices. |
| **High** | `public/app/client/cli/internal/coreproc/server/deviceactions.go:257-283`; `server.go:204-210` | `public/app/client/core_process/src/server.ts:977-987` | Go checks lockout only on a 10-second ticker. A request can run after `lockoutMs` expires and before the ticker fires; TS checks lockout in request middleware. |
| **High** | `public/app/client/cli/internal/coreproc/server/recovery.go:153-159,252-305,331-335` | `public/app/client/core_process/src/handlers/recovery_keys.ts:158-180,352-378` | Recovery-load failure does not reset account graph/trust state. Recovery redeem adds a trusted session before the API call and does not roll it back on request failure. Scope is failed recovery flows; stale trust or graph state can survive the error. |
| **High** | `public/app/client/cli/internal/coreproc/server/orgexport.go:102-110,182-195` | `public/app/client/core_process/src/handlers/org_import_export.ts:1820-1822,1916-1943`; `core/src/lib/client/envs.ts:82-109` | `debugData` uses the same debug key but Go exports raw environment keys and values. TS hashes variable names and values before writing a debug archive. A debug export can therefore disclose plaintext secrets on disk. |
| **High** | `public/app/client/cli/internal/coreproc/server/importorg.go:222-244,256-269` | `public/app/client/core_process/src/handlers/org_import_export.ts:698-815` | Go does not carry or apply org/app firewall allowlists and merge strategies. An imported org can lose IP restrictions, weakening a security control. |
| **High** | `public/app/client/cli/internal/coreproc/server/ws.go:106-112` | `public/app/client/core_process/src/server.ts:808-823` | Token mode accepts the Tauri `EnvKey-Client` UA on HTTP, but the WebSocket path runs `browserGuard` before checking that UA. A valid Tauri UA-only handshake is rejected unless its Origin is allowlisted. Desktop HTTP still works, but local live-update convergence fails in default token mode. |
| **High** | Missing `envkey/client/CLEAR_ORPHANED_BLOBS` in `public/app/client/cli/internal/coreproc/server/actions.go`; `envs.go:329-350` | `public/app/client/core_process/src/handler.ts:1200-1215`; `handlers/envs.ts:916-963,1365-1405` | Graph actions and newer environment fetches merge state without purging decrypted `envs`, `changesets`, or fetched timestamps that no longer pass current key authorization. Revoked/deleted access can remain visible in the running core until refetch/restart. The persistence subset excludes these blobs, so this is local in-memory exposure, not disk persistence. |
| **Medium** | `public/app/client/cli/internal/coreproc/server/proxy.go:102-130` | `public/app/core/src/lib/client/blob.ts:117-157` | Pending env edits are filtered by graph presence, not `authz.canUpdateEnv` or `authz.canUpdateLocals`. Losing write permission leaves stale local edits that TS drops. The API still authorizes commits; this is state-integrity/UX drift, not a server authorization bypass. |
| **Medium** | `public/app/client/cli/internal/coreproc/server/actions.go:600-608` | `public/app/client/core_process/src/server.ts:548-618` | Go diffs are built from the full state for every action. TS omits `envs`, `changesets`, `envsFetchedAt`, and `changesetsFetchedAt` except `FETCH_ENVS` and `COMMIT_ENVS`. Scope is non-fetch/commit response and local-socket patches; extra decrypted data can be sent and patch sizes can grow. |
| **Medium** | `public/app/client/cli/internal/coreproc/server/api.go:127-157` | `public/app/client/core_process/src/lib/actions/index.ts:66-84` | Go returns the first 502/503/504. TS retries each of those statuses twice with 1.5s and 3s waits. Scope is every remote action; transient upstream failures become user-visible failures instead of automatic recovery. |
| **Medium** | `public/app/client/cli/internal/coreproc/server/actions.go:308-310`; all API call sites using `s.hostURL(accountID)` | `public/app/client/core_process/src/handler.ts:435-455` and `core/src/lib/core_proc/index.ts:135-143` | Go parses no `context.hostUrl` override. Calls that rely on an explicit host are sent to the account/default host, or fail before reaching the intended self-hosted endpoint. Normal account actions using stored auth host are unaffected; registration and other explicit-host flows are in scope. |
| **Medium** | `public/app/client/cli/internal/coreproc/server/create_session.go:127-128`; `actions.go:889-956` | `public/app/client/core_process/src/handlers/sessions.ts:43-51,119-161` | Session refresh/create refetches loaded/pending env parents, initializes missing locals, and re-commits writable environments with `upgradeCrypto: true` when the org predates the 2.1 crypto envelope. |
| **Medium** | `public/app/client/cli/internal/coreproc/server/orgexport.go:182-195` | `public/app/core/src/lib/client/envs.ts:19-64`; `handlers/org_import_export.ts:1916-1937` | Go exports only the base `env` composite and reconstructs limited data. TS merges `env`, `meta`, and `inherits` composites. Scope is organization archive fidelity and inherited environment metadata. |
| **Medium** | `public/app/client/cli/internal/coreproc/server/importorg.go:141-169,434-459` | `public/app/client/core_process/src/handlers/org_import_export.ts:328-412,528-533` | Go reads selected CLI-user IDs but ignores the `importCliUsers` boolean. A request that disables CLI-user import can still regenerate selected users. |
| **Medium** | `public/app/client/cli/internal/coreproc/server/importorg.go:201-219` | `public/app/client/core_process/src/handlers/org_import_export.ts:637-674` | Go maps default role IDs but does not import changed default environment-role settings. Imported environments can inherit target defaults instead of archive settings. |
| **Medium** | `public/app/client/cli/internal/coreproc/server/importorg.go:108-115` | `public/app/client/core_process/src/handlers/org_import_export.ts:582-600` | Go checks license expiry but not `license.maxUsers`. Imports can exceed the configured active-user/invite limit. |
| **High** | `public/app/client/cli/internal/coreproc/server/initenvs.go:27-40`; `envimport.go:159-162` | `public/app/core/src/lib/graph/devices.ts:11-16` | Go returns a CLI device only when `deactivatedAt` is present and falsey. Active CLI users with no field are omitted, while numeric deactivation timestamps are treated as active because `truthy` only accepts booleans, so environment key wraps can target the wrong device set. |
| **Medium** | `public/app/client/cli/internal/coreproc/server/reencrypt.go:423-437` | `public/app/client/core_process/src/lib/envs/params.ts:62-78`; `handlers/crypto.ts:680-685` | Go rejects an empty re-encryption target list. TS filters stale targets and succeeds without posting when no keys remain. Scope is rotation retries after graph changes. |
| **Medium** | `public/app/client/cli/internal/coreproc/server/envs.go:175-218,236-299` | `public/app/client/core_process/src/lib/envs/decrypt.ts:85-139,309-340` | Go has no `keysOnly` decrypt path and still requires/decrypts blobs. Key-only fetches therefore do unnecessary work and can fail on missing blobs that TS intentionally skips. |
| **Medium** | `public/app/client/cli/internal/coreproc/server/envs.go:219-233` | `public/app/client/core_process/src/lib/envs/decrypt.ts:211-235` | Go accepts unkeyed empty blobs without validating the protocol's `isValidEmptyVal` marker. Malformed optimized-empty data can enter state. |
| **Medium** | `public/app/client/cli/internal/coreproc/server/envs.go:352-390` | `public/app/client/core_process/src/lib/envs/decrypt.ts:528-541` | Full changeset fetches do not update `changesetsFetchedAt`, so later fetch decisions can repeatedly treat the same data as stale. |
| **Medium** | `public/app/client/cli/internal/coreproc/server/commit.go:257-287` | `public/app/client/core_process/src/lib/envs/params.ts:308-394` | Go commits environment, metadata, and changeset blobs but omits inheritance-override blobs. It emits empty override state instead of the pending override values. |
| **Medium** | `public/app/client/cli/internal/coreproc/server/initenvs.go:147-160,192-305` | `public/app/client/core_process/src/lib/envs/params.ts:441-483` | Optimized empty initialization omits required plaintext empty blobs and does not apply TS empty-value validation. New empty environments can produce incomplete wire state. |
| **Medium** | `public/app/client/cli/internal/coreproc/server/actions.go:682-690` | `public/app/client/core_process/src/handlers/envs.ts:85-102` | `UPDATE_ENTRY_VAL` does not reject circular inheritance. Go can persist an inheritance loop that TS ignores. |
| **Medium** | `public/app/client/cli/internal/coreproc/server/commit.go:139-157` | `public/app/client/core_process/src/handlers/envs.ts:419-430` | An explicit empty `pendingEnvironmentIds` list is treated as “all pending” by Go. TS distinguishes an empty selection from an omitted selection. |
| **Medium** | `public/app/client/cli/internal/coreproc/server/clikeyauth.go`; registration in `actions.go` | `public/app/client/core_process/src/handlers/cli_users.ts:155-279` | Go authenticates a CLI key, verifies its keypair and trusted root, and stores the account in `cliKeyAccounts`. The CLI now accepts `--cli-envkey`/`CLI_ENVKEY` through this action; the path stays outside the frozen corpus. |

## Deliberate exclusions

The following are not counted as accidental parity gaps:

- `SIGN_IN_PENDING_SELF_HOSTED`, because its required `DEPLOY_SELF_HOSTED`
  flow is not ported.
- `LOAD_V1_UPGRADE` and `LOAD_V1_UPGRADE_INVITE`, because they belong to the
  unused v1 migration client and are not dispatched by this fork.
- CLI-key authentication, interactive prompts, local overrides, the command
  aliases, and the missing command groups were ported after this audit (see the
  `complete-cli-port` change); they are no longer deliberate exclusions.
- The frozen `blocks list` crash contract and the community `teams create` API
  gap remain as documented in the
  [CLI README](../public/app/client/cli/README.md#command-surface).

## CLI command findings outside the frozen corpus

The following command-surface findings are outside the documented 58-case
corpus. All P1/P2/P3 rows are fixed with regression tests. Project detection
covers local `ENVKEY`, `.env`, and `.envkey` resolution; the external-host
envkey lookup is not ported. These rows do not change the core-process severity
totals above or the corpus result.

| Priority | Go location | TypeScript oracle | Scope and impact |
|---|---|---|---|
| **P1** | `public/app/client/cli/internal/cmd/root.go:57-70,97-102` | `public/app/client/cli-ts/src/cmd.ts:74-96` | Parser failures before Cobra's pre-run write stderr even with `--json`; for example, `--json logs --error` is not a JSON error object. |
| **P1** | `public/app/client/cli/internal/cmd/session.go:65-72` | `public/app/client/cli-ts/src/lib/auth.ts:36-80`; `app_detection.ts:61-70,88-112,133-155` | Go lacks project detection for `ENVKEY`, `.env`, and `.envkey`; commands do not auto-select the detected account, app, or environment. |
| **P1** | `public/app/client/cli/internal/cmd/envs_write.go:40-42,279` | `public/app/client/cli-ts/src/commands/envs_cmd/set.ts:80-90,414-449` | `envs set --message` does not imply commit in Go, while TS commits after applying the message. |
| **P2** | `public/app/client/cli/internal/cmd/envparse.go:30-46`; `envs_write.go:86` | `public/app/core/src/lib/parse/index.ts:80-96,119-130`; `public/app/client/cli-ts/src/commands/envs_cmd/export.ts:36-41` | YAML export is supported by the core, but Go import accepts only JSON and dotenv. Invalid export formats also reach dispatch instead of failing at argument validation. |
| **P2** | `public/app/client/cli/internal/cmd/logs.go:47-72` | `public/app/client/cli-ts/src/commands/logs.ts:45-180` | Logs miss aliases and conflict validation for `--error`, `--start-time`, `--end-time`, `--locals`, and `--ip`, plus mutually exclusive filter rules. |
| **P2** | `public/app/client/cli/internal/cmd/logs.go:229-231` | `public/app/client/cli-ts/src/commands/logs.ts:328-333`; `core/src/lib/graph/authz/authorizers/logs.ts:33-73` | Go requires `org_read_logs` for every request. Valid target-scoped users with `app_read_logs` are rejected. |
| **P2** | `public/app/client/cli/internal/cmd/logs.go:90-97,233-280` | `public/app/client/cli-ts/src/commands/logs.ts:185-193,430-461` | Go uses fixed page size `100` outside auto mode and never dispatches `CLEAR_LOGS`; TS sizes text pages from terminal rows and clears logs on exit. |
| **P2** | `public/app/client/cli/internal/cmd/core.go:71-79`; `logs.go:31-45`; `rbac.go:19-33` | `public/app/client/cli-ts/src/cmd.ts:107-110` | Several leaf commands accept extra positional arguments that TS strict parsing rejects. |
| **P2** | `public/app/client/cli/internal/cmd/root.go:88-96`; `archives.go:15-33`; `hosts.go:11-22`; `org.go:14-38`; `rbac.go:14-34` | `public/app/client/cli-ts/src/cmd.ts:99-105` and each group's `demandCommand()` | Root and groups `archives`, `hosts`, `org`, and `rbac` show help and exit successfully without a command; TS requires a subcommand. |
| **P2** | `public/app/client/cli/internal/cmd/envs.go:51-54` | `public/app/client/cli-ts/src/commands/envs_cmd/show.ts:35-40` | `envs show` lacks the TS `--keys` alias for `--vars`. |
| **P2** | `public/app/client/cli/internal/cmd/keys.go:54-59` | `public/app/client/cli-ts/src/commands/clikeys_cmd/list.ts:30-47` | CLI-key listing filters deactivated keys but includes deleted keys. |
| **P2** | `public/app/client/cli/internal/cmd/init.go:29-31`; `hosts.go:25-27` | `public/app/client/cli-ts/src/commands/init.ts:24`; `host_cmd/resync_failover.ts:16` | `init` and `hosts resync-failover` do not force account selection when multiple accounts exist. |
| **P3** | `public/app/client/cli/internal/cmd/root.go:118-123` | `public/app/client/cli-ts/src/cmd.ts:62-65` | Global `--verbose` is missing. |
| **P3** | `public/app/client/cli/internal/cmd/accounts.go:52-59,122-146` | `public/app/client/cli-ts/src/lib/auth.ts:448-487` | Accounts list counts pending self-hosted entries but does not render them. |
| **P3** | `public/app/client/cli/internal/cmd/logs.go:291-325` | `public/app/client/core/src/lib/utils/date.ts:23-67` | Relative log-time parsing omits forms such as `2hours`, `1.5h`, and `1month`. |

## Operational evidence

### Releases

Primary GitHub API evidence checked 2026-12-12:

- [`cli-v2.8.3`](https://github.com/adebisi-fa/env-k/releases/tag/cli-v2.8.3):
  eight assets — four tarballs and four `.minisig` files.
- [`server-v2.5.0`](https://github.com/adebisi-fa/env-k/releases/tag/server-v2.5.0):
  five platform tarball/signature pairs.
- [`web-ui-v1.0.8`](https://github.com/adebisi-fa/env-k/releases/tag/web-ui-v1.0.8):
  one tarball/signature pair.
- [`cli-release` run 48859044899](https://github.com/adebisi-fa/env-k/actions/runs/48859044899):
  completed successfully for `cli-v2.8.3`.

### CapRover provenance — BLOCKED

The repository has Dockerfiles and Kubernetes manifests, but no CapRover
deployment manifest, image digest, registry attestation, or deployment export.
The local optimization report records `img-captain-envkey:3` and API v2.3.6,
but that report is an operational note, not independently verifiable image
provenance. Confirm the running app's image digest, source commit, Dockerfile,
and CapRover deployment event before treating the deployment as release
`server-v2.5.0`.

### Retention — NOT VERIFIED

The repository contains the retention migration and a dry-run-by-default purge
script. It contains no execution log, scheduler entry, or production database
query proving that purge ran. The tracked handover documents a 30-day policy;
the protected local optimization report describes a one-time 10-day cleanup.
Those claims conflict and need one operator-owned policy plus production
evidence. Binlog expiry is separate from audit-row retention.

### Recovery phrase storage — PARITY CONFIRMED; POLICY NOTE

The TS client stores `generatedRecoveryKey` in client state, and the persistence
code excludes client state. Go stores the phrase in the client slice and its
persistence code excludes `clientStates` (`persist.go:15-30`). The phrase is
therefore memory-only in both implementations and is not written to the
encrypted local-state file. This is the safer storage choice. A process restart
before the user records the phrase loses it; changing that behavior would be a
new product/security decision, not a parity fix.

## Required follow-up

1. Review and accept the nine High fixes before calling default token mode
   desktop-ready.
2. Optional: port the external-host envkey lookup that project detection uses
   when the key is not already in a local account graph.
3. Run the macOS and Windows drop-in gates on real hosts.
4. Resolve CapRover provenance and retention policy/execution evidence.
5. Review and accept the Medium and CLI P1/P2/P3 fixes along with the High
   fixes before treating the frozen corpus pass as full command-surface parity.
