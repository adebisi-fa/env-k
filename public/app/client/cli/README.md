# envk CLI — the Go CLI and core process

The CLI this repository releases. User-facing install and usage live in the
[repo README](../../../../README.md); TypeScript-CLI users should read
[docs/cli-migration.md](../../../../docs/cli-migration.md). This document is the
port's engineering record.

The port landed in `openspec/changes/port-cli-to-go`: task 3.1 provides the
cobra scaffold, readers for the frozen TS CLI 2.5.0 on-disk/keyring state, the
shared `--json` (auto-mode) output plumbing, and `envk whoami`. Task 3.2 adds
the read-oriented command clusters behind the parity fixtures; task 3.3 adds the
write-oriented clusters; task 3.4 completes the corpus-gated command surface and
passes the FULL corpus gate on the Go binary. Tasks 4.x–6.x add the Go core
process, desktop sidecar, signed releases, and this documentation cutover.
`cli-v2.8.3` is the latest published CLI release; its eight signed assets are
listed in the fork's GitHub Release.

`whoami` has **no TS CLI counterpart** (grepped `public/app/client/cli-ts/src`);
it is a plan-mandated fork addition. Its compatibility proof is a state
snapshot created by the TS CLI and read by Go, not a differential stdout
capture.

## Command surface

The Go CLI ports the full 2.5.0 command tree. `envk <group> --help` is the
authoritative command/flag list:

- **accounts** — list, device settings, accept-invite, sign-in (email or SAML),
  sign-out, lock, unlock, set/clear passphrase, set/clear lockout, set default
  account, set default device name, forget, set-host (fork addition).
- **apps** — list, collaborators, create, current, delete, duplicate, cli-keys,
  grant-access, update-access, revoke-access.
- **archives** — export. **blocks** — list, create, connect, disconnect, delete.
  **branch** — list, create, checkout, delete.
- **cli-keys** — list, create, rename, delete. **completion** — check, install,
  uninstall. **core** — status, start, stop, restart, token, rotate-token,
  install-service, uninstall-service.
- **devices** — list, authorize, pending, revoke-pending, revoke.
- **envs** — list, show, set, commit, pending, reset, export, import, with local
  override flags.
- **hosts** — resync-failover. **init** — attach an existing app or create one.
  **local-keys** — list, create, delete, regen.
- **logs**, **org** (settings, require-lockout, require-passphrase, delete),
  **rbac** (org/app/environment roles).
- **servers** — list, create, delete, regen.
- **teams** — list, create, delete, members, apps, add-member, remove-member.
- **users** — list, invite, revoke-invite, delete, update-org-role.
- **versions** — list, show, diffs, commit-diffs, revert.
- **top-level aliases** — sign-in (login/authenticate/auth), sign-out (logout),
  accept-invite, lock, unlock, pending, reset, checkout, invite,
  authorize-device, set, show, commit, export, import.

Behavior is still gated by the recorded parity corpus plus TS-generated fixtures
for the ported command paths.

### `envs import` — formats and failure behaviour

`envk envs import <app> <env> <file>` reads a file (never stdin) and tries, in
order: a JSON object of `KEY: "value"` pairs, a flat YAML map, then dotenv.

- JSON is the exact format. Multi-line values — PEM keys above all — survive with
  no quoting rules, and surrounding whitespace is trimmed, so a file written by
  `jq` (which always ends with a newline) imports as written. Without that trim a
  valid jq export fell through to the YAML and dotenv parsers, which reject JSON
  syntax, and the import failed.
- Dotenv unescapes `\n` only inside a double-quoted value. A single-quoted PEM
  from another tool keeps literal backslash-n instead of line breaks, so prefer
  JSON when any value can span lines.
- A file that parses into key names matching nothing still succeeds; check the
  reported key list rather than assuming the format was guessed correctly.
- Import stages pending changes; `envs commit` applies them, `envs reset` discards
  them. Nothing reaches the environment before the commit.
- **A parse failure never prints the file.** The error names the path and its
  size only. Environment files hold secret values, and that message reaches
  terminals, CI logs and agent transcripts: fix the format instead of dumping the
  file, and never fall back to `envs set KEY=<value>`. Two tests hold this
  behaviour: `TestEnvsImportAcceptsJSONWithTrailingNewline` and
  `TestEnvsImportDoesNotEchoFileOnParseFailure`.

### Server host switch (fork addition)

`envk accounts set-host <host>` repoints stored org accounts at a different API
origin without re-onboarding devices. It is the client-side half of moving a
deployment from the TypeScript community API to the Go `envk-server`: the
device key, account private key, token, user/org/device ids, and trust roots
stay as they are, while the cached graph, environment keys/blobs, and fetch
timestamps are cleared so the next command fetches from the new origin.

```bash
envk accounts set-host https://envk.example.com --account you@example.com
envk accounts set-host envk.example.com --all --from old.example.com
```

`--all` updates every stored account; `--from` restricts it to accounts
currently on that host. The mutation runs in the core process
(`envkey/client/SET_ACCOUNT_HOST`, a fork-local action), so CLI, desktop, and
browser UI share the same persisted state. Pointing an account back at its old
host is the rollback.

Scope limits: the target must be HTTPS-reachable; only a migrated database
keeps the existing device identity valid (a fresh server needs sign-in, invite,
device grant, or recovery); CLI-key accounts embed their host in the key and
need new keys issued on the target server.

Local ENVKEYs are server-bound too: a generated `ENVKEY` (and the
`~/.envkey/apps/<appId>.env` file `envk-source` reads) was minted by the old
server. After switching hosts, delete that file or let `envk-source` regenerate
it. Auto-generated local keys are now replaced on regeneration instead of
accumulating duplicates.

If `envk-source` reports `ENVKEY missing` right after finding `.envkey`, check
that the `envkey` CLI is on `PATH`: the auto-key path runs
`envkey local-keys create`. The fork now reports a missing CLI explicitly
instead of failing as if `.envkey` were absent.


The same release adds the TypeScript core's stale-graph recovery: a
`400 client graph outdated` response now refreshes the session (or
re-authenticates a CLI key) and re-dispatches the action once instead of
surfacing the error.


Local overrides: `envs show|set|commit --local-override`/`-l` read, stage, and
commit the current user's locals (`envParentId|userId`); the
`--override-user` (show/set) and `--override-for-user` (commit) forms target
another org or CLI user and are permission-checked. `versions list
--local-override` lists local override versions. Pending local overrides
survive a core restart and are committed with `COMMIT_ENVS`; shared values are
never modified by these flags.

Prompts: outside auto mode, commands that need a missing name, choice, token, or
passphrase prompt on the terminal (passwords are not echoed). In auto mode
(`--json`, `--json-pretty`, or a CLI key) prompts are disabled and the command
exits with the TS auto-mode prompt error.

## Fork-unsupported

These require infrastructure this fork does not ship. They fail with an explicit
error:

- `hosts destroy` — the upstream AWS self-hosted deployment/destroy tooling is
  not in this repository;
- `core report-error` — uploads logs to the upstream
  `error-reports.envkey.com` service, which this fork does not operate;
- pending self-hosted deployment sign-in (`SIGN_IN_PENDING_SELF_HOSTED`).

CLI-key authentication (`--cli-envkey` / `CLI_ENVKEY`) is supported: the key
authenticates through the core process's `AUTHENTICATE_CLI_KEY` action and takes
precedence over signed-in account selection. It conflicts with `--account` and
`--org`.

Creating a new top-level environment with `envs set` is not possible (as in the
TypeScript CLI): create environments in the web/desktop UI. `envk init` can
create a new app and its initial environments.

The write-path crypto is wired beyond the recorded session: key rotation,
invites and device grants, recovery keys, app/block/environment creation
(`COMMIT_ENVS {initEnvs:true}` key initialization), key generation, access
grants, and org archive export/import are ported and gated by
TypeScript-generated fixtures (see `docs/cli-migration.md`).

## Core-process architecture

The Go CLI does **not** reimplement client state. It speaks the documented
core-process HTTP protocol (`docs/core-process-api.md`) exactly like the TS CLI:

- `GET /alive` on 19049 then 19047 to find the running core process;
- `GET /state?clientId=<uuid>[&accountIdOrCliKey=<id>]` for client/account state;
- `POST /action {action, context:{client:{clientName:"cli",clientVersion:"2.5.0"},
  accountIdOrCliKey, clientId}}` for `REFRESH_SESSION`, `FETCH_ENVS`,
  `FETCH_LOGS`, `EXPORT_ORG`, and the write actions
  (`CREATE_APP`, `CREATE_BLOCK`, `CREATE_ENVIRONMENT` as
  `envkey/api/CREATE_ENVIRONMENT`, `UPDATE_ENTRY_VAL`, `IMPORT_ENVIRONMENT`,
  `COMMIT_ENVS`, `EXPORT_ENVIRONMENT`, `GRANT_APPS_ACCESS`, `CREATE_GROUP`).

Auth is the UA token: `EnvKey-Client|Node|<base64(JSON{nonce,data})>`, where
`{nonce,data}` is NaCl secretbox of `Client.CORE_PROC_AUTH_TOKEN` under
`sha256(deviceKey.auth)` from the TS keystore; the JSON plaintext is space
padded to a multiple of 3 so the value contains no `=`
(`internal/coreproc/token.go`; cross-checked against
`src-tauri/tests/fixtures/node-token.txt`). Group 4 replaced the TS core
process bundle with the Go server below; the HTTP client remains protocol
compatible.

After a successful dispatch the Go client re-fetches `/state` instead of
applying the RFC-6902 `diffs` patch. The server's state is the same canonical
merge the TS CLI reaches (this also preserves the logs page-accumulation
behavior), and it avoids reimplementing the patch engine in the read layer.

Human output is suppressed in auto mode (`--json`, `--json-pretty`,
`--cli-envkey`, `CLI_ENVKEY`), matching `console_io.ts`. `cliout` emits compact
JSON without HTML escaping and preserves field insertion order, so state strings
containing `<`, `>` or `&` survive `JSON.stringify` parity. Tables come from
`internal/clitable`, a cli-table3@0.6.0-compatible renderer for the non-TTY,
`NO_COLOR` capture environment.

## Go core process (task 4.1)

`internal/coreproc/server` is the process behind `envk core serve`; the visible
`core start|stop|status|restart` commands manage it exactly like the TS CLI
(`core start` adopts a compatible running core, replaces one reporting an older
version, otherwise spawns a detached `core serve` and polls `/alive` every
200 ms). Commands that need the core auto-start it the same way, matching the TS
CLI's `initCore` (`startCore`): with no core running, the first `envkey accounts
list`-style command spawns it; an already-running compatible core is adopted.
`/alive` on both ports and `/v1-alive` report the binary's stamped version.
Unstamped local builds report `2.5.0`; released binaries report their
`cli-v<version>` tag.

`core install-service` writes a per-user service that runs `core serve` at
login (the mode defaults to `token`; pass `--auth-mode ua` or set
`ENVK_CORE_AUTH_MODE` to persist a different one): a systemd user unit (`~/.config/systemd/user/envk-core.service`) on
Linux, a launchd LaunchAgent (`~/Library/LaunchAgents/dev.envk.core.plist`) on
macOS. Installing starts it immediately and stops a core started by
`core start` or the desktop shell so the service owns the ports; logs go to
`~/.envkey/logs/core.log`. On Linux, starting at boot without a login is
optional and needs lingering (`sudo loginctl enable-linger $USER`), which the
command prints. Windows has no service command.
`core uninstall-service` disables and removes the unit.

Implemented surface (`docs/core-process-api.md`, N=8 routes plus the seam):

| listener | routes | status |
|----------|--------|--------|
| main 19047 | `GET /alive`, `GET /stop` | done |
| main 19047 | `GET /state`, `POST /action` | authenticated; the recorded UI-session subset (state merge, refresh, fetch, entry edit, commit) — task 4.2 |
| main 19047 | `POST /log`, `POST /report-error` | authenticated browser-UI support routes (task 4.5) |
| status 19049 | `GET /alive`, `GET /v1-alive`, `GET /v1-upgrade-status` | done (`/v1-upgrade-status` is `{}` until the v1 upgrade flow exists) |
| websocket 19048 | push channel | authenticated; final `diffs` for `cli`/`v1` actions, `closing` on shutdown — task 4.3 |

All three listeners bind **127.0.0.1 only** (ledger ruling; deliberate
fail-closed improvement over the TS server, which binds all interfaces and
leaves `/alive`/`/stop` exposed).

**Auth modes (task 4.4).** The user-facing flag/env reference is at
https://env-k.dev/reference/cli/ and https://env-k.dev/reference/core/. `ENVK_CORE_AUTH_MODE` or `--auth-mode` on
`core start`/`serve`/`restart`/`install-service` selects `token` (default,
the browser seam) or `ua` (the desktop/2.5.0 `EnvKey-Client|envk|<token>`
User-Agent contract, exact parity). One middleware serves both: in `ua` mode
`/alive` and `/stop` stay open and everything else requires the UA token; in
`token` mode every route on every listener except `/alive` requires
`Authorization: Bearer <token>`, `/stop` included, and the WebSocket handshake
takes `?token=<token>` (or the same header). The local CLI and desktop UA
token is also accepted in token mode (browsers cannot set `User-Agent`), so
CLI commands keep working; browser requests need an allowlisted `Origin`
(`--allowed-origins` on `core start`/`restart`/`serve`, or
`ENVK_CORE_ALLOWED_ORIGINS`). Unset defaults to the hosted web UI,
`https://cloud.env-k.dev`. The flag takes a comma-separated list and a
missing scheme defaults to https:

```bash
envk core start --allowed-origins localhost:5173,envk.example.com
# https://localhost:5173, https://envk.example.com
```
`envk core token` prints that keyring-backed pairing token; the device key is
never printed. The token derives from the effective pairing secret: the
rotated secret when `core rotate-token` has written one, else the device key's
auth field; on a machine with neither (fresh install, no account needed) it
mints a pairing secret, so the command works before the core has ever run.
Missing, malformed or wrong credentials get
`401 {"error":"Unauthorized"}`. Padded and unpadded token base64 are accepted,
and the platform tag is ignored.

**First boot.** With no device key, the core generates one and dispatches
`INIT_DEVICE` exactly like `server.ts` `initReduxStore` (fresh device name,
`deviceKeyUpdatedAt`, state persisted on boot). The key is local and works
before any account exists; a config dir that cannot store it falls back to
serving empty defaults.

**State persistence.** After every successful `/action` the core persists the
TS `STATE_PERSISTENCE_KEYS` proc subset plus each account state reduced to
`pendingEnvUpdates`/`pendingEnvsUpdatedAt`/`pendingInvites`, encrypted with the
device key in the same conf file-store envelope, through a coalescing
background queue (shutdown flushes synchronously). `lastActiveAt` and
`lastAuthAt` are written with it, so a TS CLI swap cannot resurrect a stale
pending edit or a stale auth timestamp. `TestPersistedStateReadableByTSReader`
proves a Go-written store decrypts with tweetnacl + sha256, exactly like
`file_store.ts`.

Sandbox runs can move the ports with `ENVK_CORE_PROC_MAIN_PORT`,
`ENVK_CORE_PROC_WS_PORT`, `ENVK_CORE_PROC_STATUS_PORT` (defaults
19047/19048/19049); the clients in this module honor the same overrides. The
daemon logs to `~/.envkey/logs/core.log`.

## Desktop sidecar (task 4.3)

The Tauri shell spawns the bundled sidecar (`app.sidecar("envk-cli")`, dev
path `<exe dir>/envk-cli`) as `core start`. To run the real desktop app
against this Go binary in dev:

```
# 1. build the debug shell (includes the HOME-preserving spawn)
cd src-tauri && PKG_CONFIG_PATH=/usr/lib/x86_64-linux-gnu/pkgconfig:/usr/share/pkgconfig cargo build

# 2. run the full acceptance session (parity stack must be up)
scripts/parity/desktop_go_session.sh /tmp/opencode/envk-desktop-go-<name>
```

The script builds this module `CGO_ENABLED=0`, copies the build over
`src-tauri/target/debug/envk-cli` (backup restored in every exit path), runs
the app in a `/tmp/opencode` sandbox HOME, drives sign-in/bootstrap → select
app/env → read → edit → commit, then proves the WS push with a second-client
write while the UI is open. It also moves the TS `envkey-cli.js`/`envkey-core.js`
bundles aside for the run (restored afterwards) and asserts no TS CLI process
starts. See `scripts/parity/README.md` for the exact steps and safety rules.

**HOME/XDG carry.** The shell spawns the sidecar with `env_clear()` (parity with
the TS `env` replacement), then re-sets `HOME`, `USERPROFILE`, `APPDATA`,
`XDG_CONFIG_HOME` and `XDG_DATA_HOME` from the launching process.
`USERPROFILE`/`APPDATA` cover normal Windows launches (no HOME), and the spawn
**fails closed when neither HOME nor USERPROFILE is present**. Values never come
from a passwd lookup.

The fail-closed rule exists because with HOME absent, Node's `os.homedir()`
(the TS core) falls back to the account's passwd home, and the CGO-free Go
binary does the same (`os/user` on darwin calls libc `getpwuid_r` via
`cgo_import_dynamic`, so OpenDirectory works; on Linux it reads `/etc/passwd`
and misses NSS users such as LDAP/sssd). Either way an uncarried home resolves
the **real** account home — the task 4.2 incident when a respawned sidecar ran
with a cleared environment. The CLI (non-desktop) keeps the `os/user` fallback.
Debug builds also carry `SSL_CERT_FILE`/`SSL_CERT_DIR` for the local mkcert
parity stack; release builds keep the TS's empty environment.

State persistence is implemented (see "State persistence" above), so the
desktop cut-over no longer loses pending edits across a core restart. Known
remaining gaps: fresh-device bootstrap (`sign-in`/`accept-invite`
are still TS-only); and the WS frames the Go core does not emit — `update` is a
full-state refetch trigger emitted by the TS background refresh loop (not
ported, so account additions/removals from that loop reach the UI only after a
reconnect), while `envActionStatus`/`importStatus` are progress frames. The
acting UI's own async actions get their `diffs` from the HTTP response and are
not pushed back; only `cli`/`v1` actions push final diffs.

## Desktop release sidecar (task 5.2)

The desktop bundle's `envk-cli` externalBin is now this Go module, not the
upstream 2.5.0 pkg tarball:

```
scripts/release/build_sidecar.sh x86_64-unknown-linux-gnu
# -> src-tauri/binaries/envk-cli-x86_64-unknown-linux-gnu
```

The script builds `CGO_ENABLED=0` for the triple (same five triples
`fetch_sidecars.sh` accepts), stamps `coreproc.CLIVersion` through `-ldflags`,
and stages the result under the target-triple name Tauri's externalBin
requires. `--version` still prints `2.5.0`, so the desktop's bundled-version
check and stale-core upgrade path are unchanged. Native targets are executed
with `--version`; cross targets are checked statically from `go version -m`
(GOOS/GOARCH/CGO) and their runtime is PENDING-HOST.

`envk-source` (upstream name `envkey-source`) is built the same way, by
`scripts/release/build_source_sidecar.sh` from `public/sdks/envkey-source`. It
used to be fetched from the upstream S3 bucket, which is gone — and only the
linux x86_64 bytes were ever recoverable, so the darwin and windows legs had no
source sidecar to ship at any version. Building it removes the pins and the
mirror requirement; the crypto corpus in that module is the wire-compatibility
proof, and `source-release.yml` runs it before anything is signed.
`fetch_sidecars.sh` is now local-dev only: no CI path calls it.

`.github/workflows/desktop-release.yml` runs both sidecar builds per matrix leg
after `actions/setup-go`. The `envkey_source_pinned` matrix flag and the
`continue-on-error` tolerance on the windows/macOS legs are gone, since nothing
waits on a pin any more. The Linux deb was built, installed, and exercised end to
end with the bundled core process (task-5.2 report).

## Layout

```
public/app/client/cli/
  main.go                     entrypoint (binary name: envk)
  internal/cmd/root.go        cobra root, global flags, auto-mode wiring
  internal/cmd/session.go     initCore: /state, account selection, REFRESH_SESSION
  internal/cmd/{accounts,apps,blocks,branch,envs,teams_users,devices,rbac}.go
  internal/cmd/{envs_write,envparse,pending_envs}.go   write actions + pending diffs
  internal/cmd/{aliases,keys,localkeys,servers}.go      aliases + key material commands
  internal/cmd/{completion,core,hosts,init,versions}.go remaining groups
  internal/cmd/whoami.go      identity command (human + --json)
  internal/coreproc/          UA token, /state, /action, lifecycle, graph/env helpers
  internal/coreproc/server/   Go core process: listeners, auth, health, stop, 501 scope
  internal/clitable/          cli-table3-compatible table renderer
  internal/cliout/            TS console_io.ts auto-mode convention
  internal/state/             TS config dir, keyring/conf device key, local state
  testdata/state/             committed TS-CLI-created state snapshot (synthetic)
```

The module imports `public/sdks/envkey-source/crypto` for the shared
secretbox write/read crypto (same `sha256(key)` + NaCl secretbox the TS CLI
uses). `go.mod` has a `replace` to `../../../sdks/envkey-source`.

## Build / run / test

This host has a Go GOROOT quirk; set it explicitly:

```
cd public/app/client/cli
GOROOT=/home/adebisi-fa/.local/go /home/adebisi-fa/.local/go/bin/go build -o envk .
GOROOT=/home/adebisi-fa/.local/go /home/adebisi-fa/.local/go/bin/go test ./...
GOROOT=/home/adebisi-fa/.local/go /home/adebisi-fa/.local/go/bin/go vet ./...
```

Run against the committed state fixture without touching real state:

```
tmp=$(mktemp -d)
mkdir -p "$tmp/envkey"
cp testdata/state/envkey-*.json "$tmp/envkey/"
XDG_CONFIG_HOME="$tmp" DBUS_SESSION_BUS_ADDRESS=unix:path=/tmp/no-bus ./envk whoami
XDG_CONFIG_HOME="$tmp" DBUS_SESSION_BUS_ADDRESS=unix:path=/tmp/no-bus ./envk whoami --json
rm -rf "$tmp"
```

(`DBUS_SESSION_BUS_ADDRESS` points at a nonexistent bus so the OS keyring is
skipped and the TS conf fallback path is used; never point tests at the real
`~/.config/envkey` or keyring.)

Sandboxed core-process run (the daemon inherits the sandbox environment):

```
tmp=$(mktemp -d)
mkdir -p "$tmp/envkey"
cp testdata/state/envkey-*.json "$tmp/envkey/"
XDG_CONFIG_HOME="$tmp" HOME="$tmp" ./envk core start
curl -s http://127.0.0.1:19049/alive          # {"cliVersion":"2.5.0"}
XDG_CONFIG_HOME="$tmp" HOME="$tmp" ./envk core status
XDG_CONFIG_HOME="$tmp" HOME="$tmp" ./envk core stop
rm -rf "$tmp"
```

Parity gate for the read clusters (stack must be up: `scripts/parity/up.sh`,
`setup.sh`; run from the repo root):

```
scripts/parity/replay.sh --cli-exec public/app/client/cli/envk \
  --cases accounts/list,accounts/list-json,accounts/device-settings,\
org/settings,apps/list,apps/list-json,apps/collaborators,apps/collaborators-json,\
envs/ls,envs/ls-json,envs/show,envs/show-json,logs/auth-json,logs/host-logs,\
archives/export,archives/export-json \
  --setup-cases branch/create,aliases/show
```

FULL-corpus Go gate (no filter: 58 cases / 235 files, zero diff; the headline
task 3.4 gate):

```
scripts/parity/replay.sh --cli-exec public/app/client/cli/envk
```

Focused guards (faster while editing one cluster): `--groups`/`--cases` narrow
the compared set and `--setup-cases` runs TS-oracle state prerequisites without
comparing them, e.g. the write-cluster gate:

```
scripts/parity/replay.sh --cli-exec public/app/client/cli/envk \
  --groups apps,blocks,branch,envs,teams,users,devices,rbac \
  --setup-cases aliases/show
```

`branch/create` is a TS-oracle state prerequisite for a read-only selection
(the seeded envs fixtures were captured after the branch case); in the full or
write selection `branch/create` is itself a compared case, so it runs in
manifest order instead of as a setup case. The default
`scripts/parity/replay.sh` runs the full 58-case TS corpus (the oracle
self-check). The CI workflow accepts the same full-corpus Go invocation via
`candidate: public/app/client/cli/envk` after a build step, or
`candidate_artifact` from a caller job.

Scoped parity gaps and decisions:

- **Spinner frames.** The one captured spinner frame
  (`- Fetching and decrypting...`) is reproduced for the env/changeset fetch
  paths; auto mode suppresses it. Other TS spinners are not rendered.
- **`blocks list`** crashed in the frozen 2.5.0 webpack bundle
  (`TypeError: ... reading 'sortBy'`, ramda default-import interop). The TS
  source is fixed (named imports) and the fixture re-recorded from the fixed
  oracle; Go implements the intended listing (all/connected/unconnected, app
  prompt). Deviation from the original frozen recording accepted.
  `blocks create` is fully implemented.
- **`teams create`** dispatches the faithful `envkey/api/CREATE_GROUP` action
  (`{objectType:"orgUser", name}`), but the community API has no handler
  (task 1.2 genuine gap), so it cannot be fixture-captured. Its action/payload
  and failure rendering are unit-tested; the success path is unreachable
  against the parity API.
- **`envs import`** takes a file path (it does not read stdin in TS 2.5.0).
- **Commit self-heal (fork improvement).** Pending updates persist across core
  restarts but fetched changeset keys do not (TS `persistence.ts` parity), so
  TS dead-ends with "missing changesets symmetric key" when committing after a
  restart. The Go core instead fetches the missing changeset keys (keys-only)
  before sealing, then commits. If the API has no key at all (envs initialized
  empty under `optimizeEmptyEnvs` are marked updated without one), the commit
  initializes a key through the `initEnvs` path instead of dead-ending.
  The fixture imports `/sandbox/export.json` written by the preceding
  `envs/export` case, so it is stateful in capture/replay order and its
  selection must include `envs/export`. A `/dev/stdin` attempt failed in the
  capture container (ENXIO), so no fabricated stdin fixture was added.
- **Prompts.** Commands that would prompt for a missing positional in the TS
  CLI fail with `Missing required arguments or flags`. In auto mode this
  matches yargs `failFn`: TS's `console.log` is suppressed by auto mode, so
  Go exits 1 with **empty stdout** as well; text mode writes the error to
  stderr. Explicit errors that skip the prompt (`envs export/import` with an
  unknown app argument, permission failures, duplicate names) still use the
  normal auto-mode error object. `envs set/commit --local-override` and
  `--override-user`/`--override-for-user` — including every alias spelling
  (`-l`, `--local-overrides`, `-u`, `--overrides-for-user`) — are bound to the
  same flags and rejected explicitly before the core process is touched, until
  locals are ported. `envs show --local-override` and
  `--override-for-user` behave the same way; `--branches` and `--vars` are
  implemented.
- **`--json` table/list quirks.** `rbac app-roles --json` mirrors the TS array
  spread (`{"ok":true,"0":{...},"1":{...}}`); no fixture covers that form.

## Release artifacts (task 5.1)

`scripts/release/build_cli_artifacts.sh` builds, signs and verifies the four
release targets: `windows/amd64`, `darwin/amd64`, `darwin/arm64`,
`linux/amd64`. Every build sets `CGO_ENABLED=0`; each archive contains only the
static binary `envk` (`envk.exe` on Windows) at its root:

```
envk_<ver>_<os>_<arch>.tar.gz
envk_<ver>_<os>_<arch>.tar.gz.minisig
```

**Version.** `<ver>` comes from the `cli-v<ver>` tag: the workflow passes it as
`--version`, the script stamps it with
`-ldflags -X .../internal/coreproc.CLIVersion=<ver>`, and the release fails
unless the built binary's `--version` prints it. The literal in
`internal/coreproc/client.go` (2.5.0) is only the default for a manual
`--print-version` / local build, never the release's source of truth. See
[docs/versioning.md](../../../../docs/versioning.md).

**Build/sign locally** (fork key at `~/.minisign-envk/envk-fork.sec`, mode
0600, empty passphrase — never commit or copy it into the repo):

```
MINISIGN_SECRET_KEY_FILE=~/.minisign-envk/envk-fork.sec \
  scripts/release/build_cli_artifacts.sh        # all four -> dist/
# one target:
MINISIGN_SECRET_KEY_FILE=~/.minisign-envk/envk-fork.sec \
  scripts/release/build_cli_artifacts.sh --target linux/amd64 --out /tmp/envk-release
```

Signing is mandatory and fails closed: without a key the script exits before
building, and a failed signature verification leaves nothing in `--out`.

**Verify a download** against the committed fork public key:

```
minisign -V -p minisign-fork.pub -m envk_2.5.0_linux_amd64.tar.gz
tar -xzf envk_2.5.0_linux_amd64.tar.gz envk
./envk --version        # 2.5.0
```

**CI** — `.github/workflows/cli-release.yml`: tag push `cli-v<ver>` or manual
dispatch. Required repository secret `MINISIGN_SECRET_KEY` = the fork secret
key file content; when absent the build leg fails before building (a red run,
never an unsigned artifact). All four targets cross-compile on `ubuntu-latest`;
only linux is executed (`--version` plus the full-corpus parity gate).
Windows/macOS execution is PENDING-HOST and proven statically instead (archive
layout, `file` format, `go version -m` GOOS/GOARCH/`CGO_ENABLED=0`).

## TS state compatibility (exact)

TS sources: `public/app/core/src/lib/client_store/{file_store,key_store,index}.ts`,
`public/app/core/src/types/client/{state,persistence}.ts`.

### Config directory

npm `conf` 7.1.2 (`public/app/package.json: "conf": "^7.1.2"`) with
`projectName: "envkey"`, `projectSuffix: ""`:

| OS | directory |
|----|-----------|
| Linux/BSD | `$XDG_CONFIG_HOME/envkey` or `~/.config/envkey` |
| macOS | `~/Library/Preferences/envkey` |
| Windows | `%APPDATA%\envkey\Config` |

### File store (`envkey-file-store.json`)

`file_store.ts` stores one key, `local-state`
(`client_store/index.ts`), whose value is `Crypto.EncryptedData`
`{nonce,data}`: NaCl secretbox over `JSON.stringify(persistedState)` with key
`sha256(deviceKey.key)`. `STATE_PERSISTENCE_KEYS` keeps
`orgUserAccounts`, `defaultAccountId`, `defaultDeviceName`, locks, and other
non-UI state; each `accountStates` entry is persisted reduced to
`pendingEnvUpdates`, `pendingEnvsUpdatedAt` and `pendingInvites`, while
`clientStates` is not persisted.

`whoami` reads only `orgUserAccounts[<id>]` (`email`, `deviceName`, `userId`,
`orgId`, `orgName`, `hostUrl`, `token` presence), `defaultAccountId`, and
`defaultDeviceName`. Unknown fields are ignored.

### Device key (`root-device-key`)

`key_store.ts` stores `DeviceKey = {auth, key?, encryptedKey?}` as JSON:

- `auth`, `key`: 22 alphanumeric characters.
- `encryptedKey`: `{salt,data,nonce}` passphrase-sealed key (device locked;
  the file store is unreadable until it is unlocked).

Storage order matches `key_store.ts`:

1. On macOS/Windows, the OS credential store, service
   `com.envkey.local-server.root-device-key`, account `root-device-key`
   (keytar). macOS reads keytar's keychain service/account attributes through
   go-keyring. Windows uses `danieljoos/wincred` with keytar's credential
   target `service + "/" + account`; go-keyring's Windows backend joins with
   `":"` and cannot see TS-created entries.
2. On Linux, TS never uses keytar: `key_store.ts` writes the conf fallback
   `envkey-keystore-fallback.json` with a fixed integrity encryption key
   `7d359d90209b490b9771c3658543a06d`. The Go reader falls back to this file
   whenever the keyring is unavailable or has no entry.

The fallback file is conf 7 encrypted: `iv(16) || ':' || AES-256-CBC(PKCS7)`,
password `PBKDF2-HMAC-SHA512(key, utf8-iv.toString(), 10000, 32)`. Node's
`Buffer#toString("utf8")` is a WHATWG lossy decode; Go's
`strings.ToValidUTF8` collapses invalid runs and changes the PBKDF2 salt for
some IVs, so `internal/state/utf8_lossy.go` implements the WHATWG replacement
granularity. `TestUTF8LossyMatchesNode` pins the tricky sequences.

### Core-proc auth token

`getCoreProcAuthToken()` in `key_store.ts`: base64 of
`{"nonce","data"}` where `{data,nonce}` is secretbox of
`CORE_PROC_AUTH_TOKEN` (`core/src/types/client/index.ts`) under
`sha256(deviceKey.auth)`. The desktop port's `src-tauri/src/ua_auth.rs` and its
tests are the cross-implementation reference. Task 3.2 uses this in
`internal/coreproc` for every `/state` and `/action` request.

## whoami

Human output (stdout, exit 0):

```
Org: Parity Org
Email: parity-admin@parity.local
Device: parity-device
Host: localdev-community.envkey.com:2999
Status: signed in
```

`--json` / `--json-pretty` output, one object, insertion order exact:

```json
{"ok":true,"userId":"...","orgId":"...","orgName":"Parity Org","email":"parity-admin@parity.local","deviceId":"...","deviceName":"parity-device","hostUrl":"localdev-community.envkey.com:2999","signedIn":true}
```

Account selection mirrors the TS `authenticate()` order where it is
non-interactive: `--account <email|userId>` (email match is case-insensitive)
with `--org` disambiguating a duplicate email across orgs, then
`defaultAccountId`, then the only signed-in account, then the only stored
account. More than one candidate without a discriminator is an error in auto
mode instead of a prompt.

Errors: exit 1. Human mode writes the error to stderr. Auto mode writes
`{"ok":false,"error":"..."}` to stdout and nothing to stderr. A locked device
key returns the TS wording (`EnvKey is locked. Please run \`envkey unlock\`
then try again.`); `envkey unlock` itself is a later cluster.

## `--json` plumbing (auto mode)

Mirrors `public/app/client/cli-ts/src/lib/console_io.ts`:

- enabled by `--json`, `--json-pretty`, `--cli-envkey`, or `CLI_ENVKEY`
  (a bare `--json-path` does not enable it);
- at most one write; a second write is a contract error;
- success object is `{"ok":true, ...fields}` with field order preserved
  (`cliout.Object`), compact by default, 2-space indent with `--json-pretty`;
- `--json-path <lodash-style path>` filters the success object
  (`apps[0].name`); a string result prints raw, other values print JSON;
- error object is `{"ok":false,"error":"..."}`.

## Fixture provenance

`testdata/state/` is a synthetic snapshot created by the frozen TS CLI 2.5.0
inside the parity sandbox:

```
scripts/parity/capture_cli_state.sh
```

The script restores the seeded DB, starts the TS core process in a throwaway
container with `HOME=/sandbox`, runs:

```
envkey-cli.js accounts accept-invite --invite-token <seed> \
  --encryption-token <seed> --name parity-device
```

then copies out:

- `envkey-file-store.json` — `{"local-state":{"nonce","data"}}`;
- `envkey-keystore-fallback.json` — conf-encrypted `root-device-key`;
- `expected.json` — the TS CLI's own `accounts list --json` view
  (only `userId`, `orgId`, `orgName`, `hostUrl`; no secrets).

All identifiers, tokens, and keys are synthetic parity data from the local
community API; the real user config/keyring is never mounted or read.
Regenerating the fixture changes the random device key/ciphertext by design.

## Keyring on this host

`ENVK_KEYRING_SELFTEST=1 go test ./internal/state -run
TestKeyringBackendSelfTest -v` passed on this machine (D-Bus session present,
secret-service available, `libsecret` installed). The self-test uses a unique
`com.envkey.cli-go.selftest.<pid>` service and a random value, then deletes it,
so EnvKey's real keyring entries are never read or written.
