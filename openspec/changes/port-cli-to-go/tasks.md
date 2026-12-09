# Tasks

## 1. Inventory and parity harness

- [x] 1.1 Extract the core-process HTTP route inventory (method, path, auth, request/response shape per route) from `public/app/core/src` client call sites into `docs/core-process-api.md` and verify every `window.electron`-adjacent UI data path and CLI `core` command maps to a documented route
- [x] 1.2 Build `scripts/parity/`: spin up local community API (`public/app/tests` harness), run TS CLI 2.5.0 commands, capture golden fixtures (stdout, exit code, `--json` payloads, encrypted blobs, key bundles) and verify a fixture set covering all 39 command groups regenerates deterministically
- [x] 1.3 Add a CI parity job that runs any Go binary against the fixture set and fails on diff, and verify it fails on a deliberately altered fixture and passes on the TS CLI itself

## 2. Go protocol write path

- [x] 2.1 Add config encryption/decryption round-trip (rolling keys, per-config keys) to envkey-source `crypto`/`trust` packages and verify Go↔TS golden fixtures decrypt each other's outputs both directions
- [x] 2.2 Add signed payload construction (config updates, access grants) matching TS wire format and verify fixture API request bodies byte-match the TS captures against the local API
- [x] 2.3 Add recovery-key and trust-chain flows to the Go packages and verify the recovery scenarios from the parity fixtures pass

## 3. Command layer port

- [x] 3.1 Scaffold `public/app/client/cli-go` (cobra root, config dir + keyring readers compatible with TS state, `--json` plumbing) and verify it reads a TS-CLI-registered machine's state and `envk whoami` passes the parity fixture
- [x] 3.2 Port read-oriented clusters (accounts, org, apps list/info, envs get, logs, archives) and verify their parity fixture clusters pass in CI
- [x] 3.3 Port write clusters (envs set/import, apps create/grant-access, blocks, branches, teams, users, devices, rbac) and verify their parity fixture clusters pass in CI
- [x] 3.4 Port remaining groups (init, branch, completion, aliases, host, clikeys/localkeys, core cmds) and verify the full corpus passes (source-truth corpus: 21 groups / 58 cases; FULL-corpus Go replay zero diff — see task-3.4 report)
- [x] 3.5 Add `envk core token` (prints the keyring-backed pairing token for token-mode clients) and verify a fresh token authenticates a token-mode request while a wrong token is rejected
- [ ] 3.6 (optional, deferred — not implemented in this change) Add `envk core install-service` / `uninstall-service` (systemd user unit, launchd plist) so the core starts without the desktop shell; only needed if the desktop app is removed. Verify boot-time start on Linux and macOS. Deferred: needed only after the desktop app is removed; no implementation or verification in this change.

## 4. Core process port

- [x] 4.1 Implement the Go core process (gorilla/mux server per `docs/core-process-api.md`, UA auth, keyring token, health + version endpoints) and verify the desktop app's `core-process-management` scenarios pass against it (health, adopt, version report)
- [x] 4.2 Replay recorded UI request traces against the Go core process and verify responses match TS captures for the full recorded session (login → select env → read/write vars)
- [x] 4.3 Wire the desktop sidecar to the Go core process in dev and verify a full desktop login session works with the Go binary as the only CLI on the machine
- [x] 4.4 Implement the auth-mode seam: config-selected `ua` (default, parity) and `token` (bearer on HTTP, token in the WS handshake) middleware, explicit 127.0.0.1/::1 binding, and token-protected routes in token mode, and verify UA parity fixtures still pass plus a token-mode request matrix (401 without token, 200 with token on `/state`, `/stop` refused without token)
- [x] 4.5 Add the browser-UI support routes absent from the TS surface — UI log forwarding to the desktop log file and error-report invocation — and verify they refuse unauthenticated requests in token mode

## 5. Packaging and sidecar swap

- [x] 5.1 Add cross-compile release job (`CGO_ENABLED=0`, win/mac-x64/mac-arm64/linux) producing `envk_<ver>_<os>_<arch>.tar.gz` + `.minisig` with the fork keypair and verify CI artifacts run on each target OS (Linux PASS; macOS/Windows PENDING-HOST per environment ruling — see report)
- [x] 5.2 Switch `src-tauri` sidecar sourcing from upstream 2.5.0 tarballs to the Go builds and verify a desktop bundle installs and runs its bundled core process end to end (Linux PASS; macOS/Windows PENDING-HOST per environment ruling — see report)
- [x] 5.3 Update `install.sh` scripts to serve Go artifacts with mandatory signature verification and the `envkey`→`envk` symlink and verify a clean-machine install produces a working `envk` and `envkey`

## 6. Cutover and retirement

- [x] 6.1 Remove the TS CLI build from CI (source retained as parity oracle) and verify CI is green with the Go pipeline as the only CLI producer
- [x] 6.2 Update README/docs (install, CLI overview, migration note for TS-CLI users) and verify documented commands run as written against the Go CLI
- [x] 6.3 Run the drop-in gate: on machines registered by the TS CLI, install the Go CLI and verify no re-login or re-registration is required on macOS, Windows, and Linux (Linux PASS; macOS/Windows PENDING-HOST per environment ruling — see report)

## 7. UI action surface audit (2026-12-09, desktop preview)

The desktop preview hit the subset wall: opening the Logs page dispatched
`envkey/api/FETCH_LOGS` and got the structured 501. `FETCH_LOGS`/`CLEAR_LOGS`
were ported (b11166c) because the page needs them, but the audit below is the
full remaining gap: the UI dispatches 135 action types (re-measured from ui/src; the 2026-12-09 audit counted 132), the Go core answers 100 (after 7.1/7.2 + the device/offline/session tiers), leaving 35.

- [x] 7.1 Port the pure API-proxy tier (~43 actions): CRUD and settings — `RENAME_*`/`DELETE_*` apps/envs/groups/blocks/servers, `UPDATE_*_SETTINGS`, RBAC role actions, org IPs, billing, SAML/SCIM, `UPDATE_ENVS`. Spot-check shows most register with zero custom state producers — just `graphAction: true` + a loggable type. Implement as one table-driven proxy (actionType → {loggableType, graphAction}) that POSTs via `postAPIAction` with the account `graphUpdatedAt` and merges the response: full `graph` replace, or `diffs` applied with the existing `coreproc.ApplyPatch` (TS semantics: handler.ts:766-807). Verify each page's mutation reflects in the UI via the response diffs. Done 2026-12-09 (b11166c follow-up): proxy.go + 40-row table; bulkDispatchOnly/proposer actions deliberately excluded (tier C).
- [x] 7.2 Port the local-state client-action tier (~25): `CLEAR_GENERATED_*`, `RESET_*`, `SET_DEVICE_*`/`CLEAR_DEVICE_*` (passphrase/lockout proc fields), pending-invite add/remove/edit, entry row actions, `SET_UI_LAST_SELECTED_ACCOUNT_ID`. Small per-action proc-state producers, mechanical once 7.1's dispatch table accepts client actions. Done 2026-12-09: clientactions.go (21 state-only actions incl. RESET_ENVS reverse-diff recalc + DISCONNECT_CLIENT), 15 producer-wrapped proxies (org rename/settings/firewall/remove/delete, org stats, email verification, billing promotion/invoices/products, SAML provider, CREATE_GROUP, UPGRADE_SELF_HOSTED) with start/success/failure/end producers run around the tier-A forward and failure diffs shipped in the response (root.tsx applies diffs regardless of success); SIGN_OUT (CLEAR_TOKEN + slice resets), OPEN_URL (xdg-open shortcut), and the env editor (CREATE/UPDATE/REMOVE_ENTRY via a generalized envUpdate + the *_ENTRY_ROW fan-outs gated by EnvPermissions/CanUpdateLocals, both ported in coreproc authz). logs.go slice placement fixed: log fields are client-slice keys, proc writes were shadowed by the snapshot merge. `SET_DEVICE_PASSPHRASE`/`SET_DEVICE_LOCKOUT`/`CLEAR_DEVICE_*`/`UNLOCK_DEVICE`/`LOCK_DEVICE`/`INIT_DEVICE` stay 501 — device key crypto is 7.3.
- [x] Device security + offline state tier (done 2026-12-09): `SET_DEVICE_PASSPHRASE`/`CLEAR_DEVICE_PASSPHRASE`/`SET_DEVICE_LOCKOUT`/`CLEAR_DEVICE_LOCKOUT`/`UNLOCK_DEVICE`/`LOCK_DEVICE`/`INIT_DEVICE`/`FORGET_DEVICE` (deviceactions.go — key rotation + passphrase wrapping via state.SaveDeviceKey, locked-device special cases from server.ts, idle lockout ticker), `INTEGRATIONS_VANTA_RESET_EXTERNAL_AUTH`/`RESET_V1_UPGRADE` (state deletes), `CLOUD_BILLING_CHECK_V1_PENDING_UPGRADE` (producer-wrapped proxy), `RENAME_GROUP` (plain graph POST the TS core forgot to register), `IMPORT_ENVIRONMENT` (inherits:<uuid> + cycle guard), `REVERT_ENVIRONMENT` (changeset replay + entryKeys scoping), `DECRYPT_ORG_ARCHIVE` (secretbox + already-imported filtering). Also done: `REGISTER` (local keypair + signed trusted root + unauthenticated api REGISTER + newAccountStateProducer; self-hosted deployment registration stays unsupported) and `CREATE_SESSION` (detached-signature session refresh on the account's own host + verifyCurrentUser trust checks). Deferred with honest 501s: `EXPORT_ENVIRONMENT` (needs connected-block inheritance resolution), `EXPORT_ORG`/`IMPORT_ORG`, `REENCRYPT_ENVS`, `CREATE_SERVER`/`CREATE_LOCAL_KEY`/`GENERATE_KEY`, external-auth browser flows, and the crypto/trust tier below.
- [ ] 7.3 Port the crypto/trust tier — the real remaining port (35 actions): `GENERATE_KEY`, `CREATE_SERVER`/`CREATE_LOCAL_KEY`/`REVOKE_KEY`, `ACCEPT_INVITE`/`LOAD_INVITE`, `CREATE_RECOVERY_KEY`/`LOAD_RECOVERY_KEY`/`REDEEM_RECOVERY_KEY`, `REENCRYPT_ENVS`, `REGISTER`, `CREATE_SESSION`, `ACCEPT_DEVICE_GRANT`/`LOAD_DEVICE_GRANT`, `APPROVE_DEVICES`, `INVITE_USERS`, `SIGN_IN_PENDING_SELF_HOSTED`, and the graphProposer/bulk membership actions (`CREATE_ENVIRONMENT`, `DELETE_APP`/`DELETE_ENVIRONMENT`/`DELETE_GROUP`/`DELETE_GROUP_MEMBERSHIP`, `DISCONNECT_BLOCK`, `REMOVE_APP_ACCESS`, `CONNECT_BLOCKS`, `CREATE_GROUP_MEMBERSHIPS`, `GRANT_APPS_ACCESS`, `UPDATE_USER_ROLES`, `RBAC_CREATE/UPDATE_ENVIRONMENT_ROLE`, `CREATE_BLOCK`, `CREATE_CLI_USER`). These carry trust-chain and key-wrapping semantics; gate each against the TS oracle (corpus replay) before shipping, per the parity contract.
- [ ] 7.3a Shared prerequisite: port the key-set engine — `core/src/lib/graph/current_encrypted_keys.ts` (430 lines), `core/src/lib/blob/index.ts` (276), `core_process/src/lib/envs/key_set.ts` (769), plus `getConnectedBlockEnvironmentsForApp`/`getOrgAccessScopeForGroupMembers(hip)`/`getTrustChain`. Every remaining graphProposer/bulk action, `INVITE_USERS`, `APPROVE_DEVICES`, `CREATE_RECOVERY_KEY`, `CREATE_SERVER`/`CREATE_LOCAL_KEY`/`GENERATE_KEY`, `ACCEPT_INVITE`/`ACCEPT_DEVICE_GRANT`, `REDEEM_RECOVERY_KEY`, `REENCRYPT_ENVS`, `EXPORT_ORG`/`IMPORT_ORG` consumes `encryptedKeysScopeFn` → `keySetForGraphProposal` → `encryptedKeyParamsForKeySet`. Validate against the TS oracle with generated key-set fixtures before shipping any of them.
- [ ] 7.4 Special cases, case-by-case: org import/export (encrypted archives, `EXPORT_ORG`/`IMPORT_ORG`/`DECRYPT_ORG_ARCHIVE`), external-auth browser flows (`CREATE_EXTERNAL_AUTH_SESSION_*` — desktop already has `ua_auth.rs` for login), and the `server.ts` special-cases `OPEN_URL`/`LOCK_DEVICE`.
- [ ] 7.5 When a tier ships, keep the structured 501 for everything still unported — an invented handler is worse than an honest 501 (the Logs-page dialog proved the UI surfaces it cleanly).

## Workflow follow-up

- Task count: 28 tasks in this change (19 original + tasks 3.5/3.6/4.4/4.5 from the browser-access amendment + the 5 UI-action-surface tasks from section 7). 22 are complete; 3.6 (core service install) is deferred and unchecked, and section 7 (35 UI actions still answered 501 — all gated on the key-set engine (7.3a) or browser/server flows; 7.1-7.2 + device/offline/session tiers done) is recorded follow-up.
- Verify the change (`openspec verify-change port-cli-to-go`) against the specs, then archive after review.
- If archive-time review wants the static-binary property under `cli-tool-install`, re-slice that requirement from `cli-commands` during archive.
- Follow-on change `web-access-core` (stacked on this branch after cluster 4): Origin allowlist, Host check, CORS/PNA preflight, WebSocket origin policy, UI de-bridging (file dialogs, log/error bridge), and service install. Browser access ships there, not here.
- Follow-up (final-review Important 9): wire the library-proven write-path crypto (key rotation, signed grants, recovery envelopes, `ConfigEnvelope` key wrapping) into the Go core's write paths beyond the recorded session. New-environment creation and key-grant flows are not end-to-end proven today; the crypto package tests prove the primitives only.
- Follow-up (final-review Important 7): rename the desktop GUI binary from `envk` (currently the same name as the CLI) to a distinct name such as `envk-desktop` in a later change; do not rename in this change.
