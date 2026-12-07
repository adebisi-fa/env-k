# Core-process HTTP API — route inventory

Reference document for the Go core-process port (change `port-cli-to-go`, task 4.1).
Every fact below was read from source on branch `sdd/port-cli-to-go`. Ground truth is the
server: `public/app/client/core_process/src/server.ts`. Client call sites were enumerated
from `public/app/core/src/lib/core_proc/index.ts` (the only module in the core lib that
speaks this HTTP), its consumers in the CLI and UI, and the Tauri desktop bridge
(`src-tauri/src/core_proc.rs`, `src-tauri/src/ua_auth.rs`).

Schema source for request/response shapes: the TS types under `public/app/core/src/types/`
(`Client.State`, `Client.DispatchResult`, `Client.CoreDispatchResult`,
`Client.LocalSocketMessage`, `Crypto.EncryptedData`). Field names and types below are
summaries; the TS types are authoritative.

## Topology

The core process is one Node program (`public/app/client/core_process/src/index.ts`,
bundled into the CLI as `cli_core_proc.ts`) that forks a cluster worker
(`server.ts:66-78, 87-121`). Three loopback listeners:

| Listener | Process | Port (community default) | Routes |
| --- | --- | --- | --- |
| Main HTTP | cluster master | **19047** (`CORE_PROC_MAIN_PORT`) | `GET /alive`, `GET /stop`, `GET /state`, `POST /action` |
| Status HTTP | cluster worker | **19049** (`CORE_PROC_STATUS_PORT`) | `GET /alive`, `GET /v1-alive`, `GET /v1-upgrade-status` |
| Local WebSocket | cluster master | **19048** (`wsport`) | push channel (server → client only) |

Ports are overridable via argv (`--port`, `--websocket-port`, `statusPort` in
`cli_core_proc.ts`); 19047/19048/19049 are the defaults everywhere clients hardcode.

**Loopback note (correction to the task brief):** the brief states "the server has a
server-side loopback guard." It does not. Both express listeners use
`app.listen(port)` (`server.ts:127,155`) with no host argument, i.e. they bind all
interfaces. The guards that exist are (a) UA auth on the sensitive routes and (b)
client-side guards: the Tauri `core_proc_http` command refuses any URL that is not
`http://localhost|127.0.0.1:19047|19049` (`ua_auth.rs:364-374`) and the UI fetch shim
matches `^https?://(localhost|127\.0\.0\.1):1904[79]/` (`desktop_bridge.ts:164`).
`GET /alive` and `GET /stop` are unauthenticated, so on the current TS server anything
on the LAN can health-check and stop the core process. **The Go port should bind
127.0.0.1 (and/or `::1`) explicitly** — that is the guard the brief assumed exists.

## Auth

### UA token (primary mechanism)

Every request to `/state`, `/action`, and the WebSocket handshake authenticates via the
`User-Agent` header (`server.ts:924-965` `authenticateUserAgent`):

```
User-Agent: EnvKey-Client|<platform-tag>|<token>
```

- `EnvKey-Client` — `Client.CORE_PROC_AGENT_NAME`
  (`public/app/core/src/types/client/index.ts:136`). The server compares field 0 to this
  constant.
- `<platform-tag>` — field 1 is **ignored by the server** (it destructures
  `[agentName, , jsonEncryptedToken]`). The core lib sends `Node`
  (`core_proc/index.ts:30`); the Tauri shell sends `envk` (`ua_auth.rs:91,392`).
- `<token>` — base64 of the UTF-8 bytes of `JSON.stringify({nonce, data})`, where
  `{nonce, data}` is a tweetnacl `secretbox` (XSalsa20-Poly1305) envelope of the constant
  `Client.CORE_PROC_AUTH_TOKEN` = `envkey-core-process-auth-34e710d499b12d3a0bdb7bf5b3b038ea`
  (`types/client/index.ts:133-134`), under key = `sha256(deviceKey.auth)`
  (`crypto/inline.ts:110-119` decryptWithKey; Rust mirror `ua_auth.rs:215-237`).
  `deviceKey.auth` is the root device key's `auth` field from the keystore
  (`key_store.ts:168-189` `getCoreProcAuthToken`): OS keyring on macOS/Windows
  (service `com.envkey.local-server.root-device-key`, entry `root-device-key`), `conf`
  file fallback elsewhere (`~/.config/envkey/envkey-keystore-fallback.json`,
  AES-256-CBC, PBKDF2-HMAC-SHA512, 10 000 iters — see `ua_auth.rs:295-332` for the
  byte-exact format).
- **Padding rule:** the plaintext JSON is space-padded to a length divisible by 3 so the
  base64 contains no `=` (WebKitGTK rejects `=` in UA values; the server's
  tweetnacl-util decoder tolerates missing padding except when the length ≡ 2 mod 3,
  which the padding also avoids). Implemented in Rust (`ua_auth.rs:229-236`); the TS core
  lib does **not** pad (it only sets the UA itself under Node, where `=` is legal).
  The Go port must accept tokens with and without `=` and emit padded tokens for any
  webview consumer.

The server decrypts the token with the device key and compares the plaintext to
`CORE_PROC_AUTH_TOKEN`; any mismatch/missing key → `401 {"error":"Unauthorized"}`
(JSON body via `res.send`, `server.ts:1012`). The same check gates the WebSocket
handshake (`verifyClient`, `server.ts:800-815`, close 401 on failure).

### Secondary auth (v1 upgrade only)

- `GET /v1-upgrade-status` when an upgrade finished with invite tokens pending: requires
  an `Authorization` header containing JSON `{ts, signature}` — a detached nacl signature
  over `ts.toString()` by EnvKey's v1 signer key, valid 24 h
  (`server.ts:299-319`, `core/src/lib/v1_upgrade.ts:5-30`). Failure → 401 with the
  reason as **text** (`"v1 signature invalid"` / `"v1 upgrade authorization expired"`).
- `POST /action` with `action.type` `LOAD_V1_UPGRADE` / `LOAD_V1_UPGRADE_INVITE`
  bypasses UA auth (`server.ts:982-1000`); `LOAD_V1_UPGRADE` carries the same
  `{ts, signature}` payload, verified identically (401 `{"error": <reason>}` on failure).

### No auth

`GET /alive` (both ports), `GET /stop`, `GET /v1-alive`.

## Route inventory

N = 8 endpoints: 7 HTTP route registrations + 1 WebSocket. `/alive` is registered on both
HTTP servers (`server.ts:140` comment: legacy), so there are 6 unique HTTP method+path
pairs.

### 1. `GET /alive` — main server, port 19047

- **Auth:** none.
- **Request:** no params.
- **Response:** `200 {"cliVersion": string}` (CLI version from `cli/package.json`).
- **Behavior:** updates the idle-kill `lastActiveAt` (`server.ts:271-285`).
- **Quirk:** the same handler is registered on the status server, where the worker
  branch returns `503 "Service Unavailable"` until the master signals `mainStarted` —
  and then **falls through** into `res.status(200).json(...)` with headers already sent
  (`server.ts:272-284` has no `return`). The client still sees 503; the stray write
  throws `ERR_HTTP_HEADERS_SENT` server-side. Go port: return 503 and stop.
- **Called by:** core lib `isAlive` (status port first, falls back to main port,
  `core_proc/index.ts:49-66`); Tauri `core_proc.rs::is_alive` (same order, plain
  TCP HTTP/1.1 GET, `core_proc.rs:195-206,411-426`); CLI `core status` / `start` /
  `stop` / `restart` via `isAlive`.

### 2. `GET /stop` — main server, port 19047

- **Auth:** none.
- **Request:** no params.
- **Response:** `200` `text/plain` `"Stopping local server..."`, then the process
  SIGTERMs itself (`server.ts:351-357`); graceful shutdown persists redux state,
  sends `{"type":"closing"}` to every WS client, closes listeners (`server.ts:649-695`).
- **Called by:** core lib `stop` (2 s timeout, then polls `isAlive(200)` every 20 ms
  up to 7 s to confirm death, `core_proc/index.ts:67-90`); Tauri `stop_core_http`
  (identical semantics, `core_proc.rs:257-269`); CLI `core stop` / `core restart` /
  stale-version path of `core start`.
- **Note:** unauthenticated stop + non-loopback bind = LAN DoS on the TS server; see
  Loopback note.

### 3. `GET /state` — main server, port 19047

- **Auth:** UA token.
- **Query params** (built by `fetchState`, `core_proc/index.ts:91-100`; arrays
  serialize as repeated params via `toSearchParams`, `core/src/lib/utils/url.ts`):
  - `clientId` (string, **required** — uuid, unique per client process, ephemeral)
  - `accountIdOrCliKey` (string, optional — org user account id or CLI key; selects
    which account state is merged in)
  - `keys` (repeated, optional — subset of `keyof Client.State`; response is
    `pick(keys, state)`)
- **Response:** `200` with `Client.State` — a flat merge of
  `ClientProcState` (proc-level: `orgUserAccounts`, `cliKeyAccounts`, `defaultAccountId`,
  `locked`, `requiresPassphrase`, `lockoutMs`, `lastActiveAt`, `networkUnreachable`,
  `uiLastSelectedAccountId`, v1-upgrade fields, …) + the per-client state slice
  (`clientStates[clientId]`, else defaults) + the per-account slice
  (`accountStates[accountIdOrCliKey]`, else defaults: `graph`, `graphUpdatedAt`,
  `envs`, `changesets`, `pendingEnvUpdates`, `fetchSessionError`, dozens of
  `is*`/`*Error` status fields). Assembly: `core_process/src/lib/state.ts:9-40`;
  full type: `types/client/state.ts:26-487`.
  - Locked device → `200` with `Client.lockedState` (`{...defaults, locked: true}`) —
    **not** a 4xx (`server.ts:364-368`).
  - Missing `clientId` → `400 {"error": "Error: Missing clientId query parameter"}`.
  - Redux store missing → `500 {"error": "Error: Redux store is not defined."}`.
- **Side effects:** dispatches `FETCHED_CLIENT_STATE` (updates `lastActiveAt`), resets
  the lockout timer, and `lockoutMiddleware` may lock the device before responding.
- **Called by:** core lib `fetchState` → CLI `lib/core.ts` (`refreshState`,
  `initCore`, `dispatch`), `lib/app_detection.ts` (3 sites),
  `commands/apps_cmd/current.ts`; UI `components/root.tsx:164` (`fetchCoreState`,
  sometimes with `keys`), `components/upgrades/v1_upgrade.tsx:171`. In the browser/Tauri
  the core lib sends no explicit UA — the webview UA carries the token.

### 4. `POST /action` — main server, port 19047

The workhorse. Every state mutation in every client is one action dispatch here.

- **Auth:** UA token, except `LOAD_V1_UPGRADE` / `LOAD_V1_UPGRADE_INVITE` (see
  Secondary auth).
- **Request body** (`application/json`, express limit 50 mb):
  ```ts
  {
    action: { type: Client.ActionType, payload?: object }, // Client.Action.ClientAction
    context: {
      client: { clientName: "cli" | "app" | ..., clientVersion: string, clientOs?, clientArch?, clientOsRelease? },
      accountIdOrCliKey: string | undefined,
      clientId: string,
      hostUrl?: string,          // remote API host override
    },
    returnFullState?: boolean,
  }
  ```
  (`core_proc/index.ts:101-130` builds it; server reads `req.body.action`,
  `req.body.context`, `req.body.returnFullState`, `server.ts:420-436`. The server
  injects `context.localSocketUpdate`.)
- **Responses:**
  - Missing `action` or `context` → `400 {"error": "Bad request. Requires 'action' and 'context' in post body."}`.
  - Locked device: only `UNLOCK_DEVICE` (→ `unlockDevice`, wrong passphrase →
    `403 {"error": <err.message>}`), `LOAD_RECOVERY_KEY` and `INIT_DEVICE` (re-init the
    locked device; failure → `500 {"error": ...}`) are accepted; anything else →
    `403 {"error": "Error: EnvKey is LOCKED. Can only receive UNLOCK_DEVICE, INIT_DEVICE, or LOAD_RECOVERY_KEY actions."}`.
  - `UNLOCK_DEVICE` while unlocked → `422 {"error": "Error: Device isn't locked."}`.
  - `LOCK_DEVICE` without a passphrase set → `422 {"error": "Error: Cannot lock device if no passphrase is set."}`;
    success → `200 {"success": true, "state": lockedState}` (state included despite
    `returnFullState` being false).
  - `OPEN_URL` shortcut → `301 {"success": true}` with **no Location header** — opens
    the OS browser (`server.ts:442-446`). Clients must not treat 3xx as an error.
  - Success path → `200` with `Client.CoreDispatchResult`:
    - default (`returnFullState` falsy): `{ success: boolean, resultAction: {...},
      diffs: rfc6902 Patch }` — `state` is omitted and replaced by an RFC-6902 JSON-patch
      from the pre-dispatch state to the post-dispatch state (`server.ts:618-625`).
      `envs`, `changesets`, `envsFetchedAt`, `changesetsFetchedAt` are omitted from the
      patch **except** for `FETCH_ENVS` / `COMMIT_ENVS` actions.
    - `returnFullState: true`: `{ success, resultAction, state: Client.State }`.
    - The core lib's `coreMethodJson` appends `status: <http status>` to the parsed body
      (`core_proc/index.ts:43-48`), so clients see `status` on every response.
  - **Failed dispatch is still `200`**: `success: false` with `resultAction` carrying the
    failure payload (`ClientError`: API error result, client error, or fetch error).
    Only infra/lock/validation problems use non-200 codes.
- **Side effects:** async remote API calls happen inside the dispatch (the core process
  is the only component that talks to the EnvKey API); state is persisted to disk
  (`~/.envkey`) after success; new-account actions trigger org-socket (re)connects;
  for `clientName == "cli"` (and async/api actions) the diffs are also pushed to every
  local WS client (`server.ts:542-568, 610-616`).
- **Called by:** core lib `dispatchCore` → CLI `lib/core.ts::dispatch` (every CLI
  command that mutates or fetches: `initCore` runs `REFRESH_SESSION` /
  `AUTHENTICATE_CLI_KEY`; `accounts_cmd/sign_in.ts` runs `CREATE_SESSION`,
  `CREATE_EXTERNAL_AUTH_SESSION_FOR_LOGIN`, `AUTHENTICATE_CLI_KEY`, …; `disconnect`
  runs `DISCONNECT_CLIENT`), UI `components/root.tsx:262` (every UI dispatch;
  `returnFullState` for `REFRESH_SESSION` and `FETCH_ENVS`).

### 5. `GET /alive` — status server, port 19049

Same handler as route 1, in the cluster worker. When the master hasn't signaled
`mainStarted`, answers `503 "Service Unavailable"` (with the fall-through quirk above);
otherwise forwards a `clientAlive` message to the master (so status-port polling keeps
the idle-kill timer honest) and answers `200 {"cliVersion"}`.
**Called by:** core lib `isAlive` and Tauri `is_alive` — both try this port **first**
and fall back to 19047.

### 6. `GET /v1-alive` — status server, port 19049

- **Auth:** none. **Response:** `200 {"cliVersion"}`; side effect: dispatches
  `V1_CLIENT_ALIVE` in the master (marks the legacy v1 client alive).
- **Called by:** **unused-by-clients** in this fork — the EnvKey v1 desktop app (legacy
  migration path) is the only consumer.

### 7. `GET /v1-upgrade-status` — status server, port 19049

- **Auth:** conditional `Authorization: {ts, signature}` (see Secondary auth).
- **Response:** `200 {"upgradeStatus": "loaded"|"upgrading"|"finished"|"canceled"|"error"|undefined,
  "inviteTokensById"?: Record<string, {id, identityHash, encryptionKey}>}` —
  `inviteTokensById` is returned once on `finished` (the only sensitive payload this
  route ever returns, `server.ts:293-349`).
- **Called by:** **unused-by-clients** in this fork (v1 migration path only).

### 8. `ws://localhost:19048` — local WebSocket (push channel)

- **Auth:** UA token on the handshake (`verifyClient`).
- **Protocol:** server → client only (no inbound message handling is registered).
  JSON `Client.LocalSocketMessage` (`types/client/index.ts:629-648`):
  - `{"type":"closing"}` — server is shutting down
  - `{"type":"update","accountId": string|null}` — refetch state (account or global)
  - `{"type":"diffs","diffs": rfc6902 Patch}` — state patch to apply
  - `{"type":"importStatus","status": Client.ImportStatus}`
  - `{"type":"envActionStatus","status": EnvActionStatus|null}`
- **Emitters:** org-socket updates, action dispatch diffs (CLI/api/async actions),
  lock/unlock, shutdown.
- **Called by:** UI `components/root.tsx:309-320` (`ReconnectingWebSocket`, applies
  `diffs` / refetches on `update`). The CLI and Tauri shell do not connect.

## Client call-site → route mapping

Every enumerated call site maps to a documented route (or is explicitly non-HTTP).

### Core lib — `public/app/core/src/lib/core_proc/index.ts` (the only HTTP layer)

| Call site | Route |
| --- | --- |
| `coreMethod` (base URL builder: `http://localhost:{19047|19049}/{method}`, UA header set only under Node) | all HTTP routes |
| `isAlive(timeout?, useStatusPort=true)` | `GET /alive` (19049 → fallback 19047) |
| `stop()` | `GET /stop` |
| `fetchState(accountIdOrCliKey?, token?, keys?)` | `GET /state` |
| `dispatchCore(action, clientParams, accountIdOrCliKey, hostUrlOverride?, token?, returnFullState?)` | `POST /action` |

### CLI — `public/app/client/cli/src/`

| Call site | Route |
| --- | --- |
| `lib/core.ts::refreshState` | `GET /state` |
| `lib/core.ts::startCore` | `GET /alive` (adopt/stale check), `GET /stop` (stale version), + process spawn (see CLI core cmds) |
| `lib/core.ts::stopCore` | `GET /alive`, `GET /stop` |
| `lib/core.ts::restartCore` | stop + start above |
| `lib/core.ts::initCore` | `GET /alive`, `GET /state` (×2), `POST /action` (`REFRESH_SESSION` / `AUTHENTICATE_CLI_KEY`) |
| `lib/core.ts::dispatch` / `disconnect` | `POST /action` (+ `GET /state` if state cold) |
| `lib/auth.ts` sign-in flows (`CREATE_SESSION`, `AUTHENTICATE_CLI_KEY`, `CREATE_EXTERNAL_AUTH_SESSION_FOR_LOGIN`, `SIGN_IN_PENDING_SELF_HOSTED`, …) | `POST /action` |
| `lib/app_detection.ts` (3 × `fetchState`) | `GET /state` |
| `commands/apps_cmd/current.ts` (`fetchState`) | `GET /state` |
| `commands/accounts_cmd/sign_in.ts`, `accept_invite.ts` | `POST /action` |
| `commands/core_cmd/status.ts` | `GET /alive` |
| `commands/core_cmd/start.ts` | `GET /alive` (+ spawn) |
| `commands/core_cmd/stop.ts` | `GET /alive`, `GET /stop` |
| `commands/core_cmd/restart.ts` | `GET /alive`, `GET /stop` (+ spawn) |
| `commands/core_cmd/report_error.ts` | **none** — zips `~/.envkey/logs` and POSTs to `https://error-reports.envkey.com/upload-logs` (external; not core-process HTTP) |

### CLI `core` commands, honestly (brief item)

- `core start` — HTTP: `GET /alive` (adopt running core; if its `cliVersion` is older
  than the CLI's, `GET /stop` then respawn). Lifecycle: `spawn` detached
  `envkey-cli core start --inline` (production) / `npm run core-process` (dev), then
  poll `GET /alive` every 200 ms until alive (`lib/core.ts:62-115`).
- `core stop` — `GET /alive` then `GET /stop` + death poll. Pure HTTP.
- `core status` — `GET /alive` only. Pure HTTP.
- `core restart` — stop then start.
- `core report-error` — no core-process HTTP at all (external log upload).

### Desktop bridge (Tauri) — `src-tauri/`

| Call site | Route |
| --- | --- |
| `core_proc.rs::is_alive` (plain TCP HTTP/1.1 GET, 19049 then 19047) | `GET /alive` |
| `core_proc.rs::stop_core_http` | `GET /stop` |
| `core_proc.rs::start_core` / `spawn_core_daemon` | process-level: sidecar `envkey-cli core start` (env replacement + `LOG_REQUESTS=1`, carrying `HOME`/`XDG_*` from the launching process and failing closed without HOME), wait exit 0, poll `/alive`; stale-version escalation ladder (HTTP stop → owned-pid kill → `lsof` port kill) |
| `core_proc.rs::run_monitor` / `spawn_monitor` | `GET /alive` every 2 s; on death emits `lost-core-process`, restarts, emits `core-process-alive` |
| `ua_auth.rs::attach_user_agent` | no HTTP — derives the UA token and sets it on the webview (per-OS handle paths), then reloads |
| `ua_auth.rs::core_proc_http` (Tauri command) | generic GET/POST proxy for the UI: guards scheme/host/port (loopback, 19047/19049), injects `User-Agent: EnvKey-Client|envk|<token>`, strips `host`/`content-length`/`user-agent` from forwarded headers, returns `{status, body}` |
| UI fetch shim `ui/src/lib/desktop_bridge.ts:164-194` | intercepts `window.fetch` for `19047|19049` URLs → `core_proc_http` (so every core-lib `/state`, `/action`, `/alive` call from the UI's core lib goes through here under Tauri) |

### `window.electron`-adjacent UI data paths (brief item)

`public/app/client/ui/src/lib/desktop_bridge.ts` defines exactly 19 `window.electron`
methods (the Tauri replacement for the deleted Electron preload). **None are core-process
HTTP** — they are Tauri IPC commands/events, and the UI's actual data journey goes
through the core lib (`fetchState` / `dispatchCore` / WS), i.e. routes 1/3/4/8 above:

| `window.electron` method | Tauri destination |
| --- | --- |
| `chooseFilePath`, `chooseFile`, `chooseDir` | `bridge.rs` commands `choose_file_path`, `choose_file`, `choose_dir` |
| `quit` | `bridge.rs::quit` |
| `registerUpgradeAvailableHandler` / `Progress` / `Complete` / `Error` | events `upgrade-available`, `upgrade-progress`, `upgrade-complete`, `upgrade-error` (`updater.rs`) |
| `downloadAndInstallUpgrades`, `restartWithLatestVersion` | `updater.rs` commands of the same name |
| `openStripeForm`, `closeStripeForm`, `registerCloseStripeFormHandler`, `deregisterCloseStripeFormHandler` | no-ops (no Stripe window in Tauri shell; billing hidden) |
| `uiLogger` | `bridge.rs::ui_logger` |
| `reportError`, `reportErrorDialog` | `bridge.rs::report_error`, `report_error_dialog` |
| `registerLostCoreHandler`, `registerStartedCoreHandler` | events `lost-core-process`, `core-process-alive` (emitted by `core_proc.rs::run_monitor`, which is driven by `GET /alive`) |

### Local UI support routes (non-parity, browser mode — task 4.5)

Not part of the TS server surface; required once the UI runs in a browser instead of the Tauri webview. See `openspec/changes/port-cli-to-go/specs/core-process-browser-access/spec.md`.

| UI need | Today (Tauri IPC) | Route |
| --- | --- | --- |
| Log forwarding | `bridge.rs::ui_logger` | `POST /log` — append batched entries to the desktop log file (`~/.envkey/logs/core.log` by default) |
| Error report | `bridge.rs::report_error` | `POST /report-error` — run the installed CLI's `core report-error` with the message |
| Error dialog | `bridge.rs::report_error_dialog` | not needed — a browser UI shows an in-page error |

Both routes go through the one auth middleware. In `ua` mode the User-Agent token is required (like `/state`); in `token` mode `Authorization: Bearer` is required and an unauthenticated request responds 401 with no log write and no process spawn. Origin allowlist, Host check, CORS and PNA preflight are out of scope here (follow-on change `web-access-core`).

### Auth modes (task 4.4)

Startup configuration (`ENVK_CORE_AUTH_MODE`) selects the request-auth mode; one middleware serves both:

| Mode | HTTP | WebSocket | `/stop` | `/alive` |
| --- | --- | --- | --- | --- |
| `ua` (default) | `EnvKey-Client\|<tag>\|<token>` on `/state`, `/action`, `/log`, `/report-error` | UA header | open (TS parity) | open |
| `token` (opt-in) | `Authorization: Bearer <token>` on every route | `?token=<token>` or the bearer header | authenticated | open |

The token is the keyring-backed pairing value `envk core token` prints (the same secretbox envelope as the UA token; the device key is never printed). An unknown mode fails server construction. Token mode is not a supported deployment until `web-access-core` adds browser hardening.

## Session / flow: login → select env → read/write vars

All steps are `POST /action` unless noted; `context.client.clientName` is `"app"` (UI)
or `"cli"` (CLI). Action type constants: `types/client/action_type.ts` (client actions)
and `types/api/action_type.ts` (API-backed actions, dispatched through the same route).

1. **Bring up core** — `envkey-cli core start` (or Tauri `start_core`); poll
   `GET /alive` → `{cliVersion}`.
2. **Read state** — `GET /state?clientId=<uuid>` → `Client.State`. If `locked: true`,
   unlock: `POST /action UNLOCK_DEVICE {passphrase}` (response diffs are the patch from
   `lockedState` to the unlocked state).
3. **Login (UI, no accounts yet)** — email flow: `CREATE_EMAIL_VERIFICATION {email}`
   (remote server emails a code) → `CHECK_EMAIL_TOKEN_VALID {email, code}` (returns the
   `emailVerificationToken`) → `CREATE_SESSION {accountId, emailVerificationToken}`
   (`ui/src/components/shared/auth/verify_email.tsx:119,98`,
   `ui/src/components/home/sign_in.tsx:62`). Or SSO:
   `CREATE_EXTERNAL_AUTH_SESSION_FOR_LOGIN` (`sign_in_saml.tsx:161`) — the **core
   process itself** opens the browser at the provider `authUrl`
   (`openExternalUrl`, `core_process/src/handlers/external_providers.ts:491,620`) and
   polls the provider in the background; when the dispatch resolves,
   `state.completedExternalAuth` is set → `CREATE_SESSION {accountId,
   externalAuthSessionId}` (`sign_in_saml.tsx:104`). No client-dispatched `OPEN_URL`
   is involved in login. Success adds `orgUserAccounts[accountId]` (with
   `privkey`) to core state and connects the org websocket to the remote API.
   **Login (CLI)** — `envkey accounts sign-in` drives the same actions
   (`cli/src/lib/auth.ts:301,336,369,431`); CLI-key machines instead run
   `AUTHENTICATE_CLI_KEY {cliKey}`.
4. **Select account** — UI sets local `accountId`; `GET /state?clientId=…&accountIdOrCliKey=<accountId>`
   returns the merged state with that account's `graph` (apps, environments, roles).
   `REFRESH_SESSION` re-syncs the graph when `graphUpdatedAt` is stale.
5. **Read vars** — open an environment → `POST /action FETCH_ENVS
   {byEnvParentId: {…envs: true}}` (UI sends `returnFullState: true`) → decrypted
   values land in `state.envs` / changesets in `state.changesets`.
6. **Write vars** — staging edits: `CREATE_ENTRY_ROW` / `UPDATE_ENTRY_ROW` /
   `REMOVE_ENTRY_ROW {envParentId, entryKey, vals…}` (pending changeset); commit:
   `COMMIT_ENVS {pendingEnvironmentIds?, message?}` → core process encrypts and POSTs
   to the remote API; the response diffs (envs included for these two action types)
   are also broadcast over the local WS so other clients converge.
7. **Teardown** — UI `beforeunload` → `POST /action DISCONNECT_CLIENT`; CLI
   `disconnect` likewise. Device lock: `LOCK_DEVICE` (or automatic lockout after
   `lockoutMs` idle when `requiresPassphrase`).

## Counts

- **N = 8** endpoints on the server: 7 HTTP route registrations (4 on the main HTTP
  server on 19047, 3 on the status server on 19049 — `/alive` is registered on both,
  so 6 unique method+path pairs) + 1 WebSocket (19048).
- **M = 6** called by this fork's clients: `GET /alive` (both ports), `GET /stop`,
  `GET /state`, `POST /action`, `WS :19048`.
- **N − M = 2** marked `unused-by-clients`: `GET /v1-alive`, `GET /v1-upgrade-status`
  (legacy EnvKey v1 migration path; the paired `LOAD_V1_UPGRADE*` actions on `/action`
  are likewise exercised only by v1 clients).

## TS quirks the Go port must replicate (or deliberately fix)

1. **`/alive` 503 fall-through** (`server.ts:272-284`): missing `return` after the 503
   send; the follow-up 200 write throws server-side. Replicate the observable 503, not
   the throw.
2. **Failed dispatch ≠ HTTP error**: `POST /action` returns 200 with
   `success: false` + failure `resultAction` for business/API errors. Clients key on
   `success`, not status.
3. **`OPEN_URL` → 301 with JSON body, no `Location`** — must not be modeled as a
   redirect.
4. **`coreMethodJson` injects `status`** into every parsed response body.
5. **Locked `/state` is 200** with `lockedState`, not 401/403; `/action` gates locked
   state with 403/422 per action type (exact messages above).
6. **diffs are rfc6902 patches** computed with `rfc6902 createPatch`; `envs`/`changesets`
   (and their `*FetchedAt`) are omitted from patches except for `FETCH_ENVS`/`COMMIT_ENVS`.
   Clients apply with `forceApplyPatch`.
7. **Unhandled errors kill the process**: the error middleware responds
   `500 {"type":"error","error":true,"errorStatus":500,"errorReason":msg}` and then
   `gracefulShutdown(undefined, 1)` (`server.ts:629-647`) — one unhandled route error
   exits the core process. The Go port should log-and-continue instead (fix, don't
   replicate).
8. **`lockoutMiddleware` calls `next()` twice on error** (`server.ts:966-977`, no
   `return` after `next(err)`) — latent "next called multiple times" bug; fix in Go.
9. **UA middle field is ignored** — accept any value; emit `Node` (CLI) / `envk`
   (desktop) for log parity.
10. **Token base64 tolerance**: accept `=`-padded and unpadded tokens; produce
    space-padded-plaintext (no `=`) tokens for webview consumers.
11. **Cluster split**: `/alive` on 19049 lives in a forked worker and keeps the master's
    idle timer alive via IPC; `/v1-*` routes exist only there. The Go port may collapse
    this, but clients probe 19049 first and treat "no listener" as fall back to 19047.
12. **Idle kill**: master SIGTERMs itself after 24 h without any `/alive`/`/state`/
    `/action` traffic (checked every minute, 5-min grace; `idle_kill.ts`).
13. **Auto-lockout**: with `requiresPassphrase` + `lockoutMs`, any request (or the 10 s
    heartbeat) past `lastActiveAt + lockoutMs` locks the device before it is served.
14. **No loopback bind** — bind 127.0.0.1 in Go (see Topology note); the TS server
    relies on UA auth for `/state`/`/action` but leaves `/alive`/`/stop` exposed on all
    interfaces.

## Verification notes

- Route table derived by reading every `app.get`/`app.post`/`app.use` registration in
  `server.ts` (both `mainServer` and `statusServer`) plus the `ws` `verifyClient`;
  middleware order recorded (`/alive` before logger; `/stop` before auth; `/state` and
  `/action` after auth + lockout).
- Call-site enumeration: grep for `coreMethod|fetchState|dispatchCore|isAlive|CORE_PROC`
  across `public/app` (41 hits, all classified above), `19048` repo-wide (WS consumers),
  and the Tauri sources; `desktop_bridge.ts` method count verified at 19.
- No live core process was started; no samples captured (document is source-derived, so
  no live account data appears anywhere — all UUIDs/keys in examples are the public
  constants from source).

## Go implementation status (tasks 4.1 – 4.5)

`public/app/client/cli-go/internal/coreproc/server` implements this surface in three
tasks. Task 4.1 covers the process/lifecycle layer; task 4.2 adds the recorded
UI-session subset of `/state` + `/action`; task 4.3 adds the local-socket push
subset and proves a full desktop session with the Go binary as the sidecar. Task
4.4 adds the `ua`/`token` auth-mode seam and task 4.5 the two support routes.
State persistence (`local-state` writes) is the final-review fix.

| Surface | Go behavior |
| --- | --- |
| `GET /alive` (19047), `GET /alive` (19049), `GET /v1-alive` | `200 {"cliVersion":"<CLI version>"}` |
| `GET /stop` | `200 "Stopping local server..."`, then graceful listener shutdown; authenticated in token mode |
| `GET /state` | authenticated; merges the persisted TS proc/account/client state (device keystore + `local-state`), supports `clientId`, `accountIdOrCliKey` and repeated `keys`; locked device → `200` `Client.lockedState` checked before `clientId`, then missing `clientId` → `400`. Fresh install with no keystore serves empty defaults (TS would generate a device key; documented gap) |
| `POST /action` | authenticated; implements `SET_UI_LAST_SELECTED_URL`, `UPDATE_ENTRY_VAL`, `REFRESH_SESSION` (GET_SESSION + trust verification), `FETCH_ENVS` (API fetch + device-key/decryption), `COMMIT_ENVS` (encrypted UPDATE_ENVS + graph diffs + keyable verification). Other actions → `501 {"error":"Not implemented: action …","code":"not_implemented"}`. Every successful dispatch queues the TS-compatible `local-state` write |
| `POST /log`, `POST /report-error` | authenticated support routes: append UI log batches to the desktop log file; spawn the installed CLI's error-report command |
| `ws://...:19048` | authenticated push channel: `{"type":"diffs","diffs":…}` for `cli`/`v1` clients' final diffs (so an open UI sees another client's change), `{"type":"closing"}` on shutdown. The acting UI's own async actions are **not** pushed back — its HTTP response already carries the same diffs, and replaying them is not idempotent (`add /-`). Inbound frames are read and discarded (the TS registers no message handler). `update` (a full-state refetch trigger, not cosmetic), `envActionStatus` and `importStatus` are not emitted: the Go core does not port the background refresh loop that emits `update`, so account additions/removals from such a refresh won't reach the open UI until it reconnects |

| Surface | Go behavior |
| --- | --- |
| `GET /alive` (19047), `GET /alive` (19049), `GET /v1-alive` | `200 {"cliVersion":"<CLI version>"}` |
| `GET /v1-upgrade-status` | `200 {}` (no v1 upgrade state exists yet) |
| `GET /stop` | `200 "Stopping local server..."`, then graceful listener shutdown |
| `GET /state` | UA-authenticated; merges the persisted TS proc/account/client state (device keystore + `local-state`), supports `clientId`, `accountIdOrCliKey` and repeated `keys`; locked device → `200` `Client.lockedState` checked before `clientId`, then missing `clientId` → `400`. Fresh install with no keystore serves empty defaults (TS would generate a device key; documented gap) |
| `POST /action` | UA-authenticated; implements `SET_UI_LAST_SELECTED_URL`, `UPDATE_ENTRY_VAL`, `REFRESH_SESSION` (GET_SESSION + trust verification), `FETCH_ENVS` (API fetch + device-key/decryption), `COMMIT_ENVS` (encrypted UPDATE_ENVS + graph diffs + keyable verification). Other actions → `501 {"error":"Not implemented: action …","code":"not_implemented"}` |
| `ws://...:19048` | UA-authenticated push channel: `{"type":"diffs","diffs":…}` for `cli`/`v1` clients' final diffs (so an open UI sees another client's change), `{"type":"closing"}` on shutdown. The acting UI's own async actions are **not** pushed back — its HTTP response already carries the same diffs, and replaying them is not idempotent (`add /-`). Inbound frames are read and discarded (the TS registers no message handler). `update` (a full-state refetch trigger, not cosmetic), `envActionStatus` and `importStatus` are not emitted: the Go core does not port the background refresh loop that emits `update`, so account additions/removals from such a refresh won't reach the open UI until it reconnects |

The state/action subset is trace-driven and proven by the committed desktop-UI
recording + replay harness in `scripts/parity/ui_session/` (login/bootstrap →
select env → read vars → write one var → commit). The harness replays the same
requests against the frozen TS core and the Go core, compares responses with
documented normalization, and verifies the committed value decrypts back from
the API.

Rulings and deviations recorded for the port:

- All three listeners bind `127.0.0.1` only (the loopback guard the TS server lacks).
- The `/alive` 503 fall-through quirk is not replicated: the status listener returns
  `503` and stops if the main listener is not up.
- The WebSocket handshake does not enforce an Origin allowlist, matching the TS
  `verifyClient`; loopback binding plus the UA token are the guard. Task 4.4 adds the
  auth-mode seam (the `token` mode's WebSocket handshake accepts the token in the
  query string, since browsers cannot set handshake headers).
- WS pushes carry only CLI/v1 clients' final diffs. The acting desktop UI —
  including async actions such as `COMMIT_ENVS` — converges through its HTTP
  response. The TS also sends a pre-dispatch "start" patch to async app actions;
  the Go core has no separate start state and deliberately does not send the final
  patch as a substitute, because that would make the acting UI apply the same
  non-idempotent patch twice. `update` is a full-state refetch trigger (emitted by
  the TS refresh loop); the Go core does not port that loop, so it is not emitted
  and refresher-driven account changes wait for reconnect.
- State persistence mirrors `client_store/index.ts`: successful actions queue the
  `STATE_PERSISTENCE_KEYS` proc subset plus account states reduced to
  `pendingEnvUpdates`/`pendingEnvsUpdatedAt`/`pendingInvites`, encrypted with the
  device key in the same conf file-store envelope; shutdown flushes the queue.
  `lastActiveAt`/`lastAuthAt` are included, like the TS reducers.
- The desktop shell must preserve `HOME`/`USERPROFILE`/`APPDATA`/`XDG_CONFIG_HOME`/
  `XDG_DATA_HOME` for the sidecar (task 4.3) and **fails closed when neither HOME
  nor USERPROFILE is present**: absent a carried home, both Node's `os.homedir()`
  and the Go core fall back to the account's passwd home, which on a desktop launch
  is the real home (the task 4.2 incident).
  CGO-free Go on darwin calls libc `getpwuid_r` via `cgo_import_dynamic`
  (OpenDirectory-capable); the genuine CGO/passwd divergence is Linux NSS
  (LDAP/sssd), where `/etc/passwd` misses the user. Values come from the launching
  process, never a passwd lookup. The CLI (non-desktop) keeps the `os/user`
  fallback. Debug builds also carry `SSL_CERT_FILE`/`SSL_CERT_DIR` for the local
  mkcert parity stack.
- Ports are overridable for sandbox tests with `ENVK_CORE_PROC_MAIN_PORT`,
  `ENVK_CORE_PROC_WS_PORT`, `ENVK_CORE_PROC_STATUS_PORT` (defaults
  19047/19048/19049).
- The Go core does not replicate every TS state field/action at once: the committed
  trace determines the installed shape. Unrecorded actions fail closed with the
  documented not-implemented response rather than silently doing nothing.
