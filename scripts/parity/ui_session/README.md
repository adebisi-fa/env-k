# Desktop UI session recording + replay (task 4.2)

The Go core process must serve what the real desktop UI asks it to serve. This
directory holds the recorded UI→core transcript, the sandbox state it ran
against, and the harness that replays it against both the frozen TS core (the
oracle) and the Go core.

```
record_ui_session.sh   the session script used for the committed trace
finalize_trace.js      raw recording -> committed fixtures (split + secret mask)
state/                 committed synthetic sandbox state + API snapshot
fixtures/              committed trace (HTTP) + informational WS log + manifest
replay.js              replay against --core ts|go and compare
lib/                   device-key/UA-token helpers + core lifecycle runner
compare.js             committed response comparator
guard_test.js          sandbox-HOME/output safety guard test (runs on replay)
compare_test.js        comparator negative/positive tests (runs on replay)
verify_write.js        decrypt the committed value back from the API
```

## Recorder (committed, env-gated, default behavior unchanged)

`public/app/client/core_process/src/lib/ui_trace.ts`, wired into
`core_process/src/server.ts`:

- Active only when `ENVK_UI_TRACE_FILE` names a file. Without it no middleware,
  no request-body capture and no socket hook are installed; the parsing path is
  the original `express.json({limit:"50mb"})`.
- Records `GET /state` and `POST /action` only (the UI↔core state surface).
  `/alive`, `/stop` and the status-port routes are lifecycle surface (task 4.1).
  WebSocket frames are recorded into `fixtures/ws-messages.jsonl` for
  completeness and flagged non-replayed.
- Captures the exact request bytes (`express.json` `verify` hook), method, URL
  query and response status/body. One JSON object per line.
- **Recording mode serializes traced requests**: a request enters only after the
  previous response finished. The real UI fires overlapping requests (the
  bootstrap `/state` races `REFRESH_SESSION`); a sequential transcript is
  required for deterministic replay, and the UI is unaffected semantically
  because it already awaits each response. This scheduling change exists only
  while the recorder variable is set.
- A write failure never fails a core-process request.

The committed trace was produced by starting the TS core with
`ENVK_UI_TRACE_FILE` set, then driving the Tauri debug shell (task 4.1 build:
`src-tauri/target/debug/envk`, frontend on `127.0.0.1:1430`, Xvfb `:9`,
`xdotool`), against a sandbox `HOME` whose device had accepted the seeded
parity invite through the frozen TS CLI. `record_ui_session.sh` encodes exactly
those steps; it writes a new recording to its output directory and never
overwrites this fixture.

## Fixture provenance and state

All data is synthetic parity-sandbox data from the local community API:

- `state/db-after-invite.sql` — API snapshot taken after the seeded admin invite
  was accepted by the sandbox device (the UI session's starting DB state).
- `state/envkey-file-store.json`, `state/envkey-keystore-fallback.json` — the
  matching TS CLI device state (device key/auth + persisted proc state). Replay
  copies these into a fresh sandbox HOME so the device key, session token and
  decrypted blobs are the same as during recording. These are synthetic test
  credentials for the local API, equivalent to the committed
  `cli-go/testdata/state` fixture; they are never used against a real host.
- `state/default-state.json` — a `/state` capture from a fresh empty TS core,
  used as provenance for the default key set (`state_defaults.json` in the Go
  package is generated from the TS type defaults).
- `fixtures/http-trace.jsonl` — 9 recorded requests in order:
  1-2. page bootstrap `GET /state` (the Tauri shell reloads the UI after
       setting its UA token, so there are two client ids),
  3. `SET_UI_LAST_SELECTED_URL` (app route),
  4. `REFRESH_SESSION` (login/bootstrap: GET_SESSION + trusted-root/device
     verification),
  5. account-scoped `GET /state` (select the seeded signed-in account),
  6. `FETCH_ENVS` for the app + its connected block (read vars),
  7. `SET_UI_LAST_SELECTED_URL` (select the Staging environment),
  8. `UPDATE_ENTRY_VAL` (write `PARITY_KEY3`),
  9. `COMMIT_ENVS` (commit + observe).
- `fixtures/ws-messages.jsonl` — 13 WS frames from the recording. The HTTP
  trace remains the replay contract; the Go core's push subset (`diffs` +
  `closing`) is tested separately and proven live by
  `scripts/parity/desktop_go_session.sh` (task 4.3).
- `fixtures/config-key-hashes.json` — sha256 of each per-config key the
  recording saw, so replay binds actual keys to the recorded keys without
  committing them.
- Secret values are masked in the trace (`<session-token>`, `<device-privkey>`,
  `<config-key>`); the UA token is not stored at all.

## Replay

```
# Prereqs: scripts/parity/up.sh already brought the stack up.
NODE_EXTRA_CA_CERTS=~/.local/share/mkcert/rootCA.pem \
  node scripts/parity/ui_session/replay.js --core ts
NODE_EXTRA_CA_CERTS=~/.local/share/mkcert/rootCA.pem \
  node scripts/parity/ui_session/replay.js --core go \
    --go-bin public/app/client/cli/envk
NODE_EXTRA_CA_CERTS=~/.local/share/mkcert/rootCA.pem \
  node scripts/parity/ui_session/verify_write.js --home /tmp/opencode/envk-ui-session-go-home
```

Each run restores `state/db-after-invite.sql` (killing the community API's
sleeping DB sessions first, the same metadata-lock workaround task 4.1 used),
copies the device state into a fresh sandbox HOME, refuses to start if
19047/19048/19049 are busy (user-daemon safety), starts the selected core,
sends every recorded request in order with byte-identical bodies, and writes
`out/<core>-<timestamp>/actual.jsonl` + `compare.log`. The core is stopped
through `/stop` in a `finally`.

`--core ts` is the self-replay sanity check: the same trace and comparator must
pass against the oracle, proving the comparator is not tuned to the Go output.

## Live desktop session (task 4.3)

`scripts/parity/desktop_go_session.sh` runs the real Tauri debug shell with the
Go binary as its sidecar and drives the same session against a fresh sandbox:
sign-in/bootstrap → select app/env → read → edit → commit, then an external
`cli`-client edit+commit that must reach the open UI through the WS `diffs`
push (no manual refresh). It refuses busy 19047/19048/19049, kills the app
before the core in every cleanup path, hashes the real `~/.config/envkey`
before/after, moves the TS CLI bundles aside for the run, and restores the
debug sidecar. Console lines (`received N socket message diffs`, `applied
socket message diffs`) are forwarded by the Tauri shell, so WS application is
asserted from the app log, not just the screenshot.

`desktop_ws.js` is the helper: `--probe-out FILE --seconds N` records
type/diff-path summaries from the local socket; `--change` sends the external
`UPDATE_ENTRY_VAL` + `COMMIT_ENVS` as a `cli` client.

## Comparator rules and justification

`compare.js` is binding for both cores. It fails on any difference not covered
below; there is no free-form scrubber.

1. **Requests** — method, URL (including query order) and body must be
   byte-identical to the recording. Only the UA auth token differs by design:
   it is a fresh secretbox nonce over the same device auth, and the recorded
   token is not stored. The replay driver computes its own from the committed
   device state; auth is still enforced by the core.
2. **Volatile clocks** — `lastActiveAt`, `accountLastActiveAt`,
   `pendingEnvsUpdatedAt`, `deviceKeyUpdatedAt`, `graphUpdatedAt`, `lastAuthAt`,
   `pendingAt`, `timestamp`, and every value in `envsFetchedAt`,
   `changesetsFetchedAt` and `localsUpdatedAtByUserId` are session clocks and
   are normalized to `<timestamp>`. Entity `updatedAt`,
   `envsUpdatedAt`, `envsOrLocalsUpdatedAt`, `envUpdatedAt` and `keysUpdatedAt`
   are normalized **only when the recorded session's own diffs changed that
   exact graph field** (collected from the expected patch); seed object
   `updatedAt` values are compared exactly. Every normalized timestamp must be
   a plausible millisecond epoch (2020-01-01 … now+1 day), so a zero/garbage
   clock cannot hide behind `<timestamp>`. `createdAt`/`deletedAt`/`approvedAt`
   are always compared exactly.
3. **In-flight flags** — `isProcessingApi`, `isDispatchingSerialAction`,
   `isRefreshingSession`, `isFetchingSession`, `isFetchingEnvs`,
   `isFetchingChangesets`, `isUpdatingEnvs`, `cryptoStatus` are removed. These
   are request-scheduling bookkeeping, not converged state: the recording's
   step 7 shows `isProcessingApi` appearing because an unrelated background
   refresh was in flight, and step 9 removes it. Asserting those would test
   scheduling luck rather than the Go state machine. The UI does not read them
   back across requests.
4. **Secrets** — the replay validates actual `orgUserAccounts[*].token` and
   `.privkey` against the committed sandbox device state and then masks them.
   Non-empty `envs[*].key` / `changesets[*].key` values must be 22-character
   base58 per-config keys and are masked. A wrong/rotated secret still fails;
   masking never hides a value that is not the fixture's.
5. **Encrypted content / config keys** — `/state` exposes *decrypted*
   env/changeset plaintext (the core unwraps each per-user key and decrypts the
   blob). The recording supplies no ciphertext, so the comparator binds each
   `envs`/`changesets` key to `fixtures/config-key-hashes.json` (sha256 of the
   key recorded for that composite). A different or invented 22-base58 key
   fails; the key is then masked. `verify_write.js` additionally proves the Go
   commit's encrypted UPDATE_ENVS payload is stored by the API and decrypts
   back to the edited value with the device keys.
6. **Signatures** — `signedTrustedRoot` is verified with tweetnacl against the
   current device's signing key; every `trustedSessionPubkeys` entry is checked
   for `key == sha256(pubkey)` and its signature chain (invite/device-grant →
   signer) is verified. Signature bytes are then masked, because they are proof,
   not state. Public-key hashing/signing uses the TS byte order
   (`keys.signingKey` then `keys.encryptionKey`, optional `signature`).
7. **Response shape and diffs** — whenever either side of a step carries a
   `state`, both must (a missing `state` is a failure, never an envelope-only
   pass); returning a full state where the recording has `diffs` (or vice
   versa) is also a failure. `diffs` are not compared byte-wise: each
   response's patch is applied to the previous raw state and the resulting
   states are deep-compared (the UI applies the patch, so the patch must still
   apply). This matches the server's own contract: async-action diffs are
   computed from the post-start-producer state (`afterDispatchClientState`), so
   they can remove a key the client never had; applying a remove-of-missing
   path is treated as the no-op the UI's lenient patch application makes it.
   Patch encoding/order is an implementation detail.

## Go implementation subset

`internal/coreproc/server`:

| Trace action | Go behavior / TS mapping |
| --- | --- |
| `GET /state` | merge persisted proc/account/client state (`state_defaults.json` key set), pre-`FETCHED_CLIENT_STATE` snapshot, `lastActiveAt` side effect, `clientId`/account/keys query handling |
| `SET_UI_LAST_SELECTED_URL` | proc-state write (`procStateProducer`); the recorded session has no account-id dispatch |
| `UPDATE_ENTRY_VAL` | `envUpdateAction`: apply the value to the pending env-with-meta, compute forward/reverse patches, append the pending action, clear overwritten keys, set `pendingEnvsUpdatedAt` |
| `REFRESH_SESSION` | GET_SESSION API call (signed token auth meta), merge auth/graph/timestamps, verify `signedTrustedRoot` with the device key, verify the current device keyable and record trusted session pubkeys, `fetchSessionNotModified:false` |
| `FETCH_ENVS` | API FETCH_ENVS (change-set options from `graphUpdatedAt`/`envsFetchedAt`/earliest pending), unwrap per-user keys with the device privkey, decrypt env/changeset blobs, merge plaintext + fetched-at clocks |
| `COMMIT_ENVS` | collect pending envs, apply pending patches, seal env/meta/inherits/changeset blobs with the existing per-config keys, POST UPDATE_ENVS, apply returned graph diffs, verify active keyables, merge post-commit envs/changesets, clear committed pending updates, set `envsFetchedAt`/`pendingEnvsUpdatedAt` |

Actions outside that table return
`501 {"error":"Not implemented: action <type> is outside the recorded UI-session subset.","code":"not_implemented"}`.
`GET /state` without `clientId` and `/action` without `action`+`context` keep the
TS `400` messages. UA auth remains task 4.1's exact algorithm (`401` on a bad
token).

## Harness guards

- `guard_test.js` (run from `replay.js` before anything is started) refuses a
  sandbox HOME outside `/tmp/opencode/<name>`, the real `$HOME`, `/`, the
  prefix root, symlinks out of the prefix, and paths that resolve outside it.
  `prepareHome` repeats the guard immediately before its `rmSync`. Replay also
  refuses to start while 19047/19048/19049 are busy.
- `compare_test.js` (also run from `replay.js`) asserts the failure modes:
  missing `state`, missing `diffs`, a wrong config key, a changed seed
  `updatedAt`, and an implausible session clock all fail; the valid pair
  passes.
- `record_ui_session.sh` refuses busy core ports and its `cleanup` kills/waits
  the Tauri app **before** stopping the core, so the shell's crash monitor
  cannot respawn the sidecar with a cleared environment.

## Missing-keystore / locked behavior

`GET /state` checks `locked` before `clientId`, exactly like `server.ts`: a
locked device returns `Client.lockedState` (including `accountStates` /
`clientStates`) even without a `clientId`. A fresh install with no keystore
matches the TS core: the Go core generates a device key + INIT_DEVICE state
on boot (`TestFreshInstallGeneratesDeviceKey`), so `envk core token` and
persistence work before any account exists. Only a config dir that cannot
store the key falls back to serving empty defaults
(`TestUnwritableConfigDirServesEmptyDefaults`).

## Honest scope

- WS messages are not replayed by `replay.js`; the recorded UI steps converge
  through HTTP responses. The Go core's live push subset (final `diffs` for
  `cli`/`v1` actions, `closing` on shutdown) is unit-tested and proven by
  `desktop_go_session.sh`. The acting UI's own async actions are not pushed
  back (HTTP response suffices; duplicate patch application is not idempotent).
  `update` is a full-state refetch trigger, not cosmetic: the Go core does not
  port the background refresh loop that emits it, so account additions/removals
  from such a refresh reach the UI only on reconnect. `envActionStatus` and
  `importStatus` are progress frames and are not emitted.
- The desktop session starts from the committed post-invite device state, so
  no CLI sign-in command runs. Fresh-device bootstrap (`sign-in` /
  `accept-invite`) is still TS-only and out of scope for the Go cut-over; this
  is a documented gap, not hidden.
- State persistence after actions (the TS `queuePersistState` file-store write)
  is not implemented in the Go core; replay is one process and the recorded
  responses do not expose it. Without it, Go-core pending edits would not
  survive a restart. Documented as a follow-up concern, not hidden.
- The state store uses the committed default key set plus persisted state, not
  a second 460-field model; unrecorded fields that the trace does not carry are
  absent from the Go response and would fail the comparator if newly recorded.
- `verify_write.js` needs `NODE_EXTRA_CA_CERTS` because it talks to the local
  HTTPS community API (same as the parity harness).
