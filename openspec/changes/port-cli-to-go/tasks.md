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
- [ ] 3.5 Add `envk core token` (prints the keyring-backed pairing token for token-mode clients) and verify a fresh token authenticates a token-mode request while a wrong token is rejected
- [ ] 3.6 (optional, deferred) Add `envk core install-service` / `uninstall-service` (systemd user unit, launchd plist) so the core starts without the desktop shell; only needed if the desktop app is removed. Verify boot-time start on Linux and macOS

## 4. Core process port

- [x] 4.1 Implement the Go core process (gorilla/mux server per `docs/core-process-api.md`, UA auth, keyring token, health + version endpoints) and verify the desktop app's `core-process-management` scenarios pass against it (health, adopt, version report)
- [x] 4.2 Replay recorded UI request traces against the Go core process and verify responses match TS captures for the full recorded session (login → select env → read/write vars)
- [x] 4.3 Wire the desktop sidecar to the Go core process in dev and verify a full desktop login session works with the Go binary as the only CLI on the machine
- [ ] 4.4 Implement the auth-mode seam: config-selected `ua` (default, parity) and `token` (bearer on HTTP, token in the WS handshake) middleware, explicit 127.0.0.1/::1 binding, and token-protected routes in token mode, and verify UA parity fixtures still pass plus a token-mode request matrix (401 without token, 200 with token on `/state`, `/stop` refused without token)
- [ ] 4.5 Add the browser-UI support routes absent from the TS surface — UI log forwarding to the desktop log file and error-report invocation — and verify they refuse unauthenticated requests in token mode

## 5. Packaging and sidecar swap

- [x] 5.1 Add cross-compile release job (`CGO_ENABLED=0`, win/mac-x64/mac-arm64/linux) producing `envk_<ver>_<os>_<arch>.tar.gz` + `.minisig` with the fork keypair and verify CI artifacts run on each target OS
- [ ] 5.2 Switch `src-tauri` sidecar sourcing from upstream 2.5.0 tarballs to the Go builds and verify a desktop bundle installs and runs its bundled core process end to end
- [ ] 5.3 Update `install.sh` scripts to serve Go artifacts with mandatory signature verification and the `envkey`→`envk` symlink and verify a clean-machine install produces a working `envk` and `envkey`

## 6. Cutover and retirement

- [ ] 6.1 Remove the TS CLI build from CI (source retained as parity oracle) and verify CI is green with the Go pipeline as the only CLI producer
- [ ] 6.2 Update README/docs (install, CLI overview, migration note for TS-CLI users) and verify documented commands run as written against the Go CLI
- [ ] 6.3 Run the drop-in gate: on machines registered by the TS CLI, install the Go CLI and verify no re-login or re-registration is required on macOS, Windows, and Linux

## Workflow follow-up

- Verify the change (`openspec verify-change port-cli-to-go`) against the specs, then archive after review.
- If archive-time review wants the static-binary property under `cli-tool-install`, re-slice that requirement from `cli-commands` during archive.
- Follow-on change `web-access-core` (stacked on this branch after cluster 4): Origin allowlist, Host check, CORS/PNA preflight, WebSocket origin policy, UI de-bridging (file dialogs, log/error bridge), and service install. Browser access ships there, not here.
