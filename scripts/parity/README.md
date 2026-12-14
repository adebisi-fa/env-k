# envk parity harness (scripts/parity)

Golden fixture corpus for the Go CLI port (`openspec/changes/port-cli-to-go`).
Fixtures are captured from the frozen **TS CLI 2.5.0** against a **local
community API** and are the oracle every Go cluster task (2.x, 3.x) is gated
against.

**All fixture data is synthetic local-API data.** Ids, tokens, and key
material are scrubbed to placeholders by `normalize.js` (see Scrub rules), so
nothing resembling live account data can appear in the corpus.

## Layout

```
scripts/parity/
  up.sh          bring up the community API stack (public/scripts harness, idempotent)
  setup.sh       fresh DB -> API restart (boot migrations) -> seed.ts -> .state/seed.sql snapshot
  seed.ts        seeds deterministic org state via the in-process core client engine
  cases.json     case matrix (order = capture order = replay order)
  gen_command_tree.js  regenerate the Go gate fixture
                 (cli/internal/cmd/testdata/command_tree.json) from the TS
                 oracle source; the Go command-tree test asserts Go >= fixture
  capture.sh     one capture run: reset DB to snapshot -> sandboxed TS CLI -> fixtures
  replay.sh      replay fixtures/manifest.json + spec.json in order -> compare (TS or candidate CLI)
  compare.js     fixture-tree compare honoring per-case skipStderr (known-error cases)
  selection.js   group/case + TS setup-case filter shared by replay/normalize/compare
  filter_test.js unit checks for selection.js (run on every replay)
  selfcheck.sh   gate proof: TS corpus passes, one-byte altered fixture fails
  selfcheck-go-shape.sh  direct-executable dummy with different stderr passes
  run_cases.js   runs inside the container (core + accept-invite + cases or replay specs)
  normalize.js   scrub rules + manifest generation
  record_signed_payloads.sh  request-body recorder for the signed API payloads
  record_signed_payloads.js  sandbox flow used by the recorder
  gen_signed_payloads.ts     raw captures -> crypto/testdata/signed_payloads.json
  record_recovery.sh         request-body recorder for CREATE_RECOVERY_KEY + trust fixtures
  gen_recovery_fixtures.ts   raw recovery capture -> crypto/testdata/recovery.json + trust_chains.json
  verify_recovery_go.sh/.ts  decrypt/verify a Go recovery artifact with real TS crypto
  prove_recovery_interop.sh  TS->Go + Go->TS recovery proof + module tests
  verify.sh      2 captures diff + replay + state-isolation proof
  fixtures/      the corpus: manifest.json + <group>/<case-id>/{spec.json,stdout.txt,stderr.txt,exit-code,files/}
  .state/        gitignored: seed.json (invite tokens) + seed.sql (DB snapshot) + proxy-config
```

## Command groups (derived from source, not force-fit to 39)

Authoritative list = top-level command registrations in
`public/app/client/cli-ts/src/commands/index.ts` (21 imports). The plan text said
"39 command groups"; per controller ruling the real count is documented
instead: **21 groups** (20 command groups + the `aliases` group of top-level
alias commands). Leaf subcommands: 88 under `*_cmd/` dirs plus standalone
`init`, `logs`, `completion`.

Derivation of the "39" (so the mapping is auditable):

- `commands/` contains **22 top-level `.ts` modules** (incl. `index.ts`) +
  **17 `*_cmd/` subcommand dirs** = **39 entries** — the plan counted entries,
  not groups;
- `index.ts` imports **21** registration modules (all 22 files minus
  `index.ts`); each module registers exactly one top-level command group (or,
  for `aliases.ts`, the top-level alias commands);
- 3 `*_cmd/` dirs are subcommand sets of a differently-named registration
  module, not extra groups: `clikeys_cmd`→`cli_keys.ts`,
  `localkeys_cmd`→`local_keys.ts`, `serverkeys_cmd`→`servers.ts`;
- therefore **21 groups** (22 − index = 21), matching the 21 imports.

| # | group | CLI name |
|---|-------|----------|
| 1 | accounts | `accounts` / `account` |
| 2 | aliases | top-level aliases (`sign-in`, `show`, `set`, `pending`, `commit`, `checkout`, `invite-user`, `grant-device`, ...) |
| 3 | apps | `apps` / `app` |
| 4 | archives | `archives` / `archive` |
| 5 | blocks | `blocks` / `block` |
| 6 | branch | `branch` / `branches` |
| 7 | cli-keys | `cli-keys` / `cli-key` |
| 8 | completion | `completion` |
| 9 | core | `core` |
| 10 | devices | `devices` / `device` |
| 11 | envs | `envs` / `environments` |
| 12 | hosts | `hosts` / `host` |
| 13 | init | `init` |
| 14 | local-keys | `local-keys` / `local-key` |
| 15 | logs | `logs` |
| 16 | org | `org` |
| 17 | rbac | `rbac` |
| 18 | servers | `servers` / `server` |
| 19 | teams | `teams` / `team` |
| 20 | users | `users` / `user` |
| 21 | versions | `versions` |

## Stack bring-up (as run)

Host prerequisites: docker daemon up, node 24 + npm on PATH, go on PATH,
mkcert, sudo (one-time `/etc/hosts` entry).

```
scripts/parity/up.sh      # = public/scripts create_db/start_dbs + start_local_proxy + express API
scripts/parity/setup.sh   # seed + snapshot (run once, and whenever cases.json needs new state)
```

`up.sh` wraps the repo harness scripts (`public/scripts/create_db`,
`start_dbs`, `start_local_proxy`, express `npm run start` — the same pieces
`start_api_community_dev` runs) with three Linux adaptations, applied without
editing the Mac-oriented harness scripts:

1. the nginx proxy conf inside the ephemeral `nginx-https-local` container
   gets `proxy_pass http://host.docker.internal` rewritten to the docker
   bridge gateway IP (Linux docker does not resolve `host.docker.internal`
   via nginx's resolver); the rewrite is applied to a copy in
   `.state/proxy-config`, never the tracked repo file;
2. `127.0.0.1 localdev-community.envkey.com` is appended to `/etc/hosts`
   (needed by the host-side seed script; sudo, idempotent);
3. the API runs with no-op `xsel`/`notify-send` stubs (`.bin/`) first on PATH:
   its dev-mode email-verification handler copies tokens to the clipboard and
   posts a desktop notification, which fails headless and 500s the request.

Health evidence: `curl http://localhost:3014/` -> `API OK` and
`curl -k https://localdev-community.envkey.com:2999/` -> `API OK`.
(The brief said API on :3000; the repo's `.env` actually uses `EXPRESS_PORT=3014`
behind the :2999 HTTPS proxy — and :3000 is occupied on this host.)

## Seeded state (synthetic, fixed names)

`seed.ts` mirrors `public/app/tests/__tests__/helpers/auth_helper.ts`
(`registerWithEmail`) using the same in-process engine as the jest suite
(`public/app/test_core`), with fixed identities:

- org `Parity Org`, owner `parity-owner@parity.local` (device `seed-device`)
- app `parity-app` (envs committed on development/staging/production), block
  `parity-block` connected to the app (teams are not creatable on the
  community API — the `teams` group captures `list` only)
- invited **Org Owner** `parity-admin@parity.local` — the CLI sandbox identity
  (Org Owner needed for `org settings` / archive export); invite + encryption
  tokens land in `.state/seed.json`

`seed.ts` awaits every dispatch (no timer races) and, after `COMMIT_ENVS`,
verifies the committed env state contains `PARITY_KEY1/2/3` with the expected
values; `setup.sh` only writes `.state/seed.sql` after that check passes
(`SEED VERIFY ok: ...`).

The DB is snapshotted (`mysqldump`) after seeding; **every capture run restores
the snapshot first**, so runs see fresh equivalent API state. The seeded invite
expires 24h after `setup.sh` runs — a capture/replay failing with
`invite expired` means it is time to re-run `setup.sh`.

## State isolation (non-negotiable rule)

The CLI client hardcodes core-proc ports 19047/19049
(`public/app/core/src/lib/core_proc/index.ts`), and this host runs a live user
core process there. Every capture therefore runs the built CLI + its core
process inside a **throwaway docker container** (`envkey-parity-capture`):

- own network namespace -> 19047/19049 free; the host user's core process is
  unreachable and never stopped;
- `HOME=/sandbox` -> fresh device key + file store
  (`~/.config/envkey/*`, `~/.envkey/logs` all inside the container);
- fresh container per capture run -> identical starting state.

`verify.sh` proves the real `~/.envkey` + `~/.config/envkey` checksum is
unchanged before/after (contents never printed).

`core status` and friends are captured against the sandbox core inside the
container (the "different port space" option from the brief) — no case is
CI-only.

## Capture + determinism + replay

```
scripts/parity/capture.sh [OUT_DIR]   # default fixtures/
scripts/parity/verify.sh              # 2 captures + diff + replay + isolation
scripts/parity/replay.sh [FIXTURES]   # replay committed corpus (TS CLI default)
scripts/parity/selfcheck.sh           # altered-fixture FAIL + TS PASS proof
```

**Order contract (critical).** Case execution order is the order in
`cases.json`. `normalize.js` preserves it in `manifest.json` (never sorts) and
replay MUST follow it: several cases are stateful and depend on earlier ones —
`apps/list` before `apps/create`, `branch/list` before `branch/create`,
`local-keys/list` before `local-keys/create`, `envs/set` before `envs/commit`,
`versions/list` after the seeded commit. Replaying alphabetically changes API
state and invalidates fixtures.

Per case the harness records `spec.json` (argv/stdin/env/cwd/artifacts),
`stdout.txt`, `stderr.txt`, `exit-code`, and `files/` for plaintext side-effect
artifacts. `spec.json` is **fully resolved at capture time** (no
`{{seed.*}}`/`{{workdir}}` placeholders; cwd/artifact paths are the sandbox
paths actually used), so a Go harness can execute it mechanically. Container
env: `NO_TTY=1 TERM=dumb NO_COLOR=1 COLUMNS=100 SHELL=/bin/bash`, stdin closed
(prompts fail fast rather than hang), per-case timeout 90 s.

Determinism bar: two `capture.sh` runs against fresh equivalent API state
(snapshot restore) produce **byte-identical** fixtures after normalization.
Replay bar: `replay.sh` re-executes `spec.json` in `manifest.json` order against
fresh equivalent state, normalizes with the same rules, and `compare.js` against
the committed fixtures must report no differences (the property 1.3's CI
enforces for the Go binary). `compare.js` is byte-exact for every file except
`stderr.txt` of cases whose `spec.json` has `"skipStderr": true`: those are the
known-error fixtures, where exit code + scrubbed stdout are the contract and
error text (JS stack traces) is implementation-specific.

### `--json` (auto-mode) coverage

The corpus includes machine-readable `--json` cases (auto-mode: JSON on stdout,
prompts disabled — the CLI contract the Go port must match byte-for-byte after
scrubbing) alongside the human-readable text cases. Covered groups: accounts,
aliases, apps, blocks, branch, cli-keys, devices, envs (list/show/commit),
local-keys, logs, rbac, servers, teams, users, versions (see
`cases.json`; each `-json` case id). Notable uses: `envs commit --json` skips
the interactive confirm and actually commits (the text path would abort on the
closed-stdin prompt), `logs --auth --json` exercises the org-scope read with
`pageSize: 100` (the community API schema requires a `loggableTypes` filter).

### Side-effect artifacts

`files/` captures deterministic plaintext artifacts written by a case:
`envs/export` -> `export.json`, `init/attach-app` -> `.envkey`. The archives
export writes an **encrypted** archive whose key is random per run; the binary
file is excluded (stdout carries the scrubbed path/key), see "Encrypted blobs".

### Scrub rules (applied by normalize.js, in order)

| rule | matches | replaced with |
|------|---------|---------------|
| home-path | `/sandbox` | `<home>` |
| binary-identity | `completion`'s "binary is not named 'envkey'" warning line (TS script path / Go `envk` / absent behind `envkey` symlink) | line removed — binary identity only; stable completion output kept |
| cli-path | `/cli/envkey-cli.js` in stack traces/usage output | `<cli-path>` |
| uuid | any UUID (org/user/device/app/env/branch ids) | `<uuid>` |
| iso-timestamp | `2026-01-01T00:00:00.000Z` | `<timestamp>` |
| datetime | `2026-01-01 00:00[:00]` | `<timestamp>` |
| date | `2026-01-01` (archive filenames) | `<date>` |
| epoch-ms | 13-digit epoch | fixed `1700000000000` (type-preserving; scrubbed JSON stays parseable) |
| ip | dotted IPv4 (logs client IP) | `<ip>` |
| relative-time | `N minutes ago` | `<relative-time>` |
| envkey-triple | `64hex-22alnum[-host]` | `<envkey>` |
| encryption-token | `identityHash_encryptionKey` | `<encryption-token>` |
| invite-token | `i_...` | `<invite-token>` |
| hex64 | bare 64-hex | `<hash>` |
| json-secret | values of `token/key/cliKey/recoveryKey/encryptionKey/identityHash/skey/privkey/pubkey/authToken/signature` JSON fields | `"<secret>"` |
| long-token | 40+ char random alnum runs | `<token>` |
| archive-key | archive `Encryption Key:` line | `<archive-encryption-key>` |
| node-deprecation | `(node:N) [DEPxxxx] DeprecationWarning...` + hint line | removed (runtime noise; identical for Go comparison) |
| uptime | `up ...` (core status) | `up <uptime>` |
| pid | `pid: N` | `pid <pid>` |

`spec.json`, `exit-code`, and the manifest are not scrubbed: they contain no
volatile values and must stay byte-exact for replay.

### Encrypted blobs / key bundles

EnvKey encrypts each object with per-branch random key material, so raw
encrypted blobs are **not** reproducible across seeds. The corpus therefore
captures the **plaintext-equivalent + ids** (decrypted env values via the CLI
read paths, key ids as `<uuid>`/`<hash>` placeholders), and any encrypted
material that does surface (recovery keys, cli keys, local keys, server
ENVKEYs) is scrubbed to `<envkey>`/`<encryption-token>`/`<secret>` per the
rules above. The Go port must reproduce the same scrubbed plaintext-equivalent
output; byte-level encryption parity is explicitly out of scope (random keys).

## Coverage (21 groups / 58 cases, 23 with `--json`)

One meaningful case per group at minimum; write commands exercised on the
seeded state; `--json` (auto-mode) variants for every group whose command
implements `autoModeOut`. See `fixtures/manifest.json` (authoritative order +
list) and `cases.json` (matrix).

| group | cases | notes |
|-------|-------|-------|
| accounts | list, list-json, device-settings | signed-in sandbox device |
| aliases | show, show-json | top-level `show` alias |
| apps | list, list-json, create, create-json, collaborators, collaborators-json, grant-access-json | create is a write on the throwaway API; grant-access grants the seeded Basic User the Developer app role (auto-mode result) |
| archives | export, export-json | writes org archive inside sandbox (encrypted file excluded) |
| blocks | list, create, create-json | `list` captures a 2.5.0 bundle crash (see below); create is the meaningful case |
| branch | list, list-json, create | list runs before create (order contract) |
| cli-keys | list, list-json, create | create hits 2.5.0 `-1` device-limit check (see below) |
| completion | check | needs `.bashrc` in sandbox HOME (harness provides) |
| core | status | sandbox core process (isolated container) |
| devices | list, list-json | owner + sandbox device |
| envs | ls, ls-json, show, show-json, set, commit, export, import, import-json | commit is `--json` (skips prompt, actually commits); export captures `files/export.json`; import reads that file in the following cases (TS import takes a path, not stdin) |
| hosts | resync-failover | community API: no handler (error path) |
| init | attach-app, attach-app-json | attaches seeded app in workdir; captures `files/.envkey` |
| local-keys | list, list-json, create | key material scrubbed |
| logs | auth-json, host-logs | `--auth --json` is the successful org-scope read; `--host` error path |
| org | settings | Org Owner invite required (no autoModeOut in this command) |
| rbac | org-roles, org-roles-json, app-roles, environment-roles | |
| servers | list (with app arg), list-json, create | server ENVKEY scrubbed |
| teams | list, list-json | community API: list works, create has no handler |
| users | list, list-json | owner + invited admin/basic |
| versions | list, list-json | seed commit history |

### Known TS-2.5.0 / community-API quirks captured as error fixtures

These are the frozen oracle's real behavior against the community API — the Go
port must decide bug-for-bug parity per case (1.3 contract below):

- `blocks list` (any form): crashes in the built bundle with
  `TypeError: ... reading 'sortBy'` (ramda interop in the webpack bundle).
  Exit 1; JS stack frames are build-specific and NOT comparable across
  implementations — compare exit code + scrubbed stdout only.
- `cli-keys create`: 2.5.0 checks `numActive >= license.maxDevices` without
  treating `-1` as unlimited, so every create is refused ("limit of -1
  devices"). Exit 1.
- `hosts resync-failover`: community API has no failover handler ("No handler
  matched the API action type").
- `logs --host`: community API rejects the CLI payload ("Invalid payload").
  The successful logs path is covered by `logs --auth --json`.

The four fixtures above carry `"skipStderr": true` in `cases.json` and in their
committed `spec.json`, so `compare.js` excludes their `stderr.txt` from the
parity diff. Their exit code and scrubbed stdout are still compared
byte-exactly; a Go port may emit its own error text on stderr.

## Stack bring-up evidence

```
$ curl -s http://localhost:3014/                       -> API OK
$ curl -sk https://localdev-community.envkey.com:2999/ -> API OK
$ scripts/parity/verify.sh
DETERMINISM OK: two capture runs byte-identical
REPLAY OK: corpus replayed byte-identically with the TS CLI in documented order
STATE ISOLATION OK: real ~/.envkey + ~/.config/envkey checksum unchanged before/after
```


## Replay contract for the Go port (task 1.3)

A Go binary replays the corpus by:

1. **same stack**: `up.sh` then restore `.state/seed.sql` (fresh equivalent
   API state; `setup.sh` regenerates it via API boot migrations + `seed.ts`);
2. **same sandbox** (mechanics that affect fixture bytes):
   - throwaway container (or netns) with **free ports 19047/19048/19049**,
     `--hostname envkey-parity` (this is the default device name printed by
     `accounts list`/`device-settings`), fresh `HOME=/sandbox`;
   - `--add-host localdev-community.envkey.com:host-gateway`,
     `NO_TTY=1 TERM=dumb NO_COLOR=1 COLUMNS=100 SHELL=/bin/bash`,
     `ENVKEY_CLOUD_PROD_HOST=localdev-community.envkey.com:2999`,
     `NODE_EXTRA_CA_CERTS=<mkcert rootCA>` (the Go client needs the
     `localdev-community.envkey.com` API host override + trusted CA or an
     equivalent `insecure` flag for this local dev cert);
   - a shell init file exists in `$HOME/.bashrc` (completion case);
3. **same setup**: fresh device sign-in exactly as `fixtures/manifest.json#setup`:
   `accounts accept-invite --invite-token <seed.json:inviteToken>
   --encryption-token <seed.json:encryptionToken> --name parity-device`.
   The replay sandbox does **not** reuse the TS device file store/keys — both
   sides create a fresh device via the seeded invite (device id/timestamps are
   scrubbed). This is exactly what `replay.sh` does. Setup runs with the **TS
   oracle** even for a Go candidate until the write clusters port
   `accept-invite`; the candidate then reads that device state.
4. **same order**: iterate `fixtures/manifest.json` groups/cases in listed
   order (capture order, stateful — never alphabetical) and for each
   `fixtures/<group>/<case>/spec.json` run the Go binary with its resolved
   `argv`, `stdin`, `env`, `cwd`; copy/compare `spec.artifacts` as `files/`;
5. **same normalization**: apply `normalize.js` scrub rules to stdout/stderr
   and artifacts, then compare against `stdout.txt`/`stderr.txt`/`exit-code`/
   `files/` with `compare.js`. `spec.json` + `exit-code` are byte-exact (not
   scrubbed). Cases whose `spec.json` has `"skipStderr": true` (the known-error
   fixtures above) skip the `stderr.txt` comparison; their exit code + scrubbed
   stdout are still enforced.

CI note: the container approach is CI-portable (docker + repo mount +
`--add-host host-gateway`); the `/etc/hosts` + host seed steps only apply to
the host-side seeding, which CI can replace by running `seed.ts` in the same
container network.

## Candidate CLI entrypoint (Go port)

The sandbox runner treats the CLI as an entrypoint array, not a hardcoded
script:

- `run_cases.js` reads **`PARITY_CLI`** = JSON array
  `[executable, ...leadingArgs]`, default
  `["node", "/cli/envkey-cli.js"]` (the TS 2.5.0 self-check). Each selected
  case's `argv` is appended after the leading args. **Setup** (`accept-invite`)
  and the final `core stop` always use the TS oracle entrypoint
  (`["node","/cli/envkey-cli.js"]`), and `--setup-cases` prerequisites also run
  with it; the candidate only runs the compared cases. Both entrypoints are
  echoed in the replay log.
- `replay.sh` keeps the TS default and adds the candidate + filter form:

  ```
  replay.sh [FIXTURES_DIR] [--cli-exec HOST_PATH] [--cli-arg ARG]...
            [--groups LIST] [--cases LIST] [--setup-cases LIST]
  ```

  `--cli-exec` mounts the binary's directory read-only at `/candidate` and runs
  `/candidate/<basename>`; every `--cli-arg` becomes a leading arg. The binary
  must be self-contained (a static Go build is ideal): it sees `/cli` (TS
  bundle), `/fixtures`, `/parity`, `/out`, and its own directory. No flags means
  the full committed-corpus TS self-check (`REPLAY OK`). Exit codes: `0` zero
  diff, `1` diff or infrastructure failure, `2` bad invocation.

  Filtering is additive and **does not change the default full corpus**:

  - `--groups accounts,org,apps` selects every case of those groups;
  - `--cases accounts/list,envs/show` selects individual cases (union with
    `--groups`);
  - selected cases always execute/compare in `manifest.json` order, never the
    requested order;
  - `--setup-cases branch/create,aliases/show` runs state prerequisites with
    the TS oracle **before** the candidate and never captures/compares them.
    They are required when a selected fixture depends on earlier capture
    state: the seeded `envs/ls` branch comes from `branch/create`, and
    `aliases/show` warms the core's envs cache (the captured `envs/show`
    stderr is empty only because of that warmth). Go reproduces the captured
    `- Fetching and decrypting...` spinner frame on cold-cache env/changeset
    fetches; auto mode suppresses it.

  Selection is built by `selection.js` (unit-checked by `filter_test.js` on
  every replay), passed to `run_cases.js` as `PARITY_FILTER`, to `normalize.js`
  as `PARITY_SELECTION`, and to `compare.js` to skip unselected expected files
  and the subset `manifest.json`.

  FULL-corpus Go gate (task 3.4, no filter = 58 cases / 235 files):

  ```
  scripts/parity/replay.sh --cli-exec public/app/client/cli/envk
  ```

  Example (Go read clusters, task 3.2):

  ```
  scripts/parity/replay.sh --cli-exec public/app/client/cli/envk \
    --cases accounts/list,accounts/list-json,accounts/device-settings,\
  org/settings,apps/list,apps/list-json,apps/collaborators,apps/collaborators-json,\
  envs/ls,envs/ls-json,envs/show,envs/show-json,logs/auth-json,logs/host-logs,\
archives/export,archives/export-json \
    --setup-cases branch/create,aliases/show
  ```

`capture.sh` keeps the TS CLI (it produces the oracle); only replay accepts a
candidate. The core process remains the TS bundle: the parity stack contract is
a fresh device signing into the same core/API, and the Go CLI talks to the same
local core HTTP surface.

Host ownership: `run_cases.js` requires `HOST_UID`/`HOST_GID` (set by
`capture.sh`/`replay.sh` to the invoking user) and chowns `/out` to them; CI
runners are not UID 1000. `replay.sh` additionally chowns `/out` before
`normalize.js` and uses a fresh `mktemp` output dir per run, so a stale
foreign-owned tree cannot break a retry.

## CI parity job (`.github/workflows/cli-parity.yml`)

Triggers: `pull_request` and `push` scoped to `scripts/parity/**`,
`public/app/client/cli/**` and the workflow file; `workflow_dispatch` with
inputs `candidate` (`ts` default | path to a prebuilt executable | https URL),
`candidate_args` (space-separated leading args), `groups`, `cases` and
`setup_cases`; `workflow_call` with the same inputs plus `candidate_artifact`
(artifact name), so a later cli-go build job can call this workflow instead of
duplicating it. Empty filter inputs keep the full-corpus behavior.

Candidate sources:

- **path** (dispatch only): executable already present on the runner, e.g. a
  build step added to this workflow before the replay;
- **URL** (dispatch): downloaded to `scripts/parity/.state/candidate/envk`;
- **artifact** (`workflow_call` only): `actions/download-artifact@v4` fetches a
  same-run artifact. A dispatch run cannot use this (there is no prior job to
  upload the artifact and no `run-id`/token is supplied). The artifact must
  contain an `envk` executable at its root. This is the supported
  `workflow_call` path: a reusable workflow runs in a fresh workspace, so a
  caller's plain `candidate: <path>` would not bring the caller's build output
  with it. Caller sketch:

  ```yaml
  jobs:
    build:
      steps:
        - run: CGO_ENABLED=0 go build -o envk ./public/app/client/cli
        - uses: actions/upload-artifact@v4
          with: { name: envk-linux-amd64, path: envk }
    parity:
      needs: build
      uses: ./.github/workflows/cli-parity.yml
      with: { candidate_artifact: envk-linux-amd64 }
  ```

Job (ubuntu-latest, Node 24): install mkcert (pinned release download; the CA is
generated but never installed into the system trust store) -> generate the local
proxy certificate into `public/resources/local_proxy/certs` -> `npm ci
--legacy-peer-deps` at the repo root and in `public/app` -> `up.sh` -> `setup.sh`
(fresh DB, boot migrations, seed, snapshot) -> resolve the candidate (artifact /
URL / path) -> `replay.sh [--cli-exec ...] [--groups/--cases/--setup-cases]`.
Any normalized diff fails the job.
`CAROOT` is set once at job level and shared by `setup.sh` (host seed) and
`replay.sh` (sandbox CA mount).

Local equivalent of every step except the GitHub-only ones
(`actions/checkout`, `actions/setup-node`, `actions/download-artifact`, and the
runner's mkcert binary download): `npm ci --legacy-peer-deps` (root and
`public/app`), the mkcert cert command, `up.sh`, `setup.sh`, `replay.sh`. The
candidate-resolution shell (path absolutization and URL download from a local
HTTP server), the replay-arg assembly, and artifact-root resolution were also
simulated locally.

**Not proven on GitHub Actions yet** (task 1.3 landed without a push): a green
workflow run, runner docker / `--add-host host-gateway` behavior, npm
install duration/cache, the action steps themselves, and the candidate
artifact download. Cold builds were proven locally (both `public/app/core/build`
and `public/app/client/cli-ts/build` removed, then rebuilt by `setup.sh` /
`replay.sh`) but not on a runner; their duration is part of the timeout risk.
The host-ownership fix (`HOST_UID`/`HOST_GID`, not a hardcoded 1000) is
code-verified and passes the normal local run (UID 1000), but **no non-1000
execution has been run — not even simulated**; it stays runner-unproven until a
green CI run.
Locally proven: the TS default replay, a direct-executable dummy candidate with
different stderr, the self-check below, and the cold-build run.

## Self-check proof (altered fixture must fail)

```
scripts/parity/selfcheck.sh [FIXTURES_DIR]
```

1. replays the committed corpus with the TS default -> expects exit 0;
2. copies the corpus to a temp dir, appends **one byte** to
   `accounts/list-json/stdout.txt`, replays the copy -> expects exit 1, a
   `REPLAY FAIL`, and a diff naming that file.

The committed fixtures are checksummed before/after and never modified. This is
the failure proof for the CI gate, run through the same `replay.sh` the workflow
calls.

`scripts/parity/selfcheck-go-shape.sh` is the Go-shape proof: a **direct
executable** (no `node`, no leading args) whose stdout/exit code proxy the TS
CLI but whose stderr differs on the four known-error cases must PASS; the same
replay compared with `skipStderr` stripped must FAIL on `blocks/list` stderr;
and a dummy that tampers with stdout on an error case must FAIL. Two replays,
~1 minute on the local stack.

## Adding cases

Append to `cases.json` (`{group, id, argv, stdin?, env?, cwd?, artifacts?,
note?}`; `{{seed.*}}` placeholders substitute from `.state/seed.json`,
`cwd: "{{workdir}}"` = fixed per-case sandbox workdir; insert cases in
execution order and keep read-before-write), run `setup.sh` if seed state
changed, then `capture.sh` + `verify.sh`, commit regenerated `fixtures/`.

`stdin` is passed to the child as bytes. A command that needs an input *file*
cannot read `/dev/stdin` reliably in the capture container (opening it returns
ENXIO), so file-dependent cases should consume an earlier case's artifact
(the `envs/import` cases read the `envs/export` output and must stay after it
in manifest order).

## Signed-payload fixtures (Go CLI port, task 2.2)

The signed API payload classes are gated by
`public/sdks/envkey-source/crypto/testdata/signed_payloads.json`:

- **config update**: `UPDATE_ENVS.payload.encryptedByTrustChain` (device-signed
  `UserTrustChain`)
- **access grant**: `GENERATE_KEY.payload.signedTrustedRoot` (generated-keyable
  signed `RootTrustChain`)

NaCl ed25519 signing is deterministic, so the Go test proves **byte equality**
with the captured TS signature, not just verification success. The fixture
stores the decoded signed message (the exact `JSON.stringify` bytes the
signature covers), the ordered chain entries, and the signer privkey.

```
scripts/parity/record_signed_payloads.sh   # recapture + regenerate fixture
cd public/sdks/envkey-source && \
  GOROOT=/home/adebisi-fa/.local/go go test ./crypto/... -run TestSignedPayload -v
```

Recording mechanism: the script patches a **copy** of the nginx proxy conf in
`.state/proxy-config/` with a JSON `log_format` containing `$request_body`,
reloads the proxy, runs the TS flows in the throwaway capture container, then
restores the proxy conf and removes the recorder log. Bodies are committed with
`meta` removed (auth token/client/session metadata/`graphUpdatedAt`); the signed
payload and the rest of the action body are exactly as sent. Reruns change key
material and ciphertext bytes by design (fresh sandbox device/server keys).

The scripted flow is `branch create` + `servers create --branch` (GENERATE_KEY;
its key set also signs the device trust chain), then `envs set --branch` +
`envs commit <app> <branch>` (UPDATE_ENVS). To reach the UPDATE_ENVS signed
path, the recorder deletes the branch environment's `env`-part key rows from
the synthetic DB between stages and clears the core cache: the commit then
regenerates the key and wraps it for the branch's server keyable. The seed
snapshot restores the mutation on the next run; `cases.json`/fixtures are
untouched.

## Recovery-key + trust-chain fixtures (Go CLI port, task 2.3)

`public/sdks/envkey-source/crypto/testdata/recovery.json` and
`trust_chains.json` gate the recovery and trust-chain ports:

- **recovery**: a real TS CLI 2.5.0 `CREATE_RECOVERY_KEY` request from
  `accounts accept-invite` — the printed 12-word phrase, `identityHash`, the
  device-signed recovery pubkey, the phrase-sealed private key, and the
  recovery-key-signed `RootTrustChain`.
- **trust chains**: that captured root chain plus a multi-hop root replacement
  (`old root -> intermediate -> new root`) built with real TS
  `signPublicKey`/`signJson`, with wrong-signer, broken-chain, unsigned-pubkey,
  tampered-signature, entry-order, malformed-shape and cycle reject cases.

```
scripts/parity/record_recovery.sh          # recapture CREATE_RECOVERY_KEY + regenerate both fixtures
scripts/parity/prove_recovery_interop.sh   # TS->Go tests + fresh Go->TS decrypt/verify + full module tests
```

TS recovery keys are sealed with `secretbox(sha256(phrase))` — **no salt and no
PBKDF2 iterations** (the 300000-iteration KDF is only for passphrase-locked
keys). TS phrases have **no checksum**: a mistyped word derives a different
key, so decryption fails. The Go API mirrors that (`DecryptRecoveryPrivkey`
rejects corrupted phrases at secretbox authentication). The 1952-word list is
copied from `public/app/core/src/lib/crypto/phrase.ts` (MIT repo; xkcd
password-generator attribution preserved in `crypto/phrase_wordlist.go`) and
pinned by `RecoveryPhraseWordlistSHA256`, which the fixture generator computes
from the TS source.

Recording mechanism is the same nginx `$request_body` capture as task 2.2
(proxy-config copy + EXIT-trap restore), reusing `record_signed_payloads.js`
for the isolated sandbox run. Only synthetic parity key material is committed;
ciphertext bytes change on every rerun and interop is proven by mutual
decryption/verification.

## Crypto interop fixtures (Go CLI port, task 2.1)

The config-encryption write path is gated by two committed synthetic fixtures
in `public/sdks/envkey-source/crypto/testdata/`:

```
scripts/parity/gen_crypto_fixtures.sh     # regenerate ts_to_go.json (real TS crypto) and go_to_ts.json (Go)
scripts/parity/verify_go_crypto.sh [f]    # TS @core/lib/crypto/inline decrypts a Go fixture
scripts/parity/prove_crypto_interop.sh    # TS->Go test + fresh Go->TS proof + full module tests
```

`KDF` vectors (passphrase + fixed salt -> derived key) and keypairs are
deterministic; nonces, PBKDF2 salts, and generated config keys are random, so
interop is proven by mutual decryption, never equal ciphertext. Regeneration
changes ciphertext bytes by design.

## Desktop UI session trace (Go core process, task 4.2)

`scripts/parity/ui_session/` records a real Tauri UI session against the frozen
TS core (login/bootstrap → select env → read vars → write one var → commit) and
replays it against both cores:

```
node scripts/parity/ui_session/replay.js --core ts
node scripts/parity/ui_session/replay.js --core go --go-bin public/app/client/cli/envk
NODE_EXTRA_CA_CERTS=~/.local/share/mkcert/rootCA.pem \
  node scripts/parity/ui_session/verify_write.js --home /tmp/opencode/envk-ui-session-go-home
```

The recorder (`core_process/src/lib/ui_trace.ts`, `ENVK_UI_TRACE_FILE`), the
committed trace/state provenance, and the response comparator rules are
documented in `scripts/parity/ui_session/README.md`.

## Desktop session with the Go sidecar (task 4.3)

The cut-over rehearsal runs the real Tauri desktop shell with the Go binary as
its only CLI sidecar:

```
# stack up + seed snapshot, debug shell built, mkcert CA present
scripts/parity/desktop_go_session.sh /tmp/opencode/envk-desktop-go-<name>
```

The script:

1. refuses busy core ports and captures hashes of the real
   `~/.config/envkey/{envkey-keystore-fallback,envkey-file-store}.json`;
2. restores the committed post-invite DB snapshot and copies the committed
   synthetic device state into a fresh `/tmp/opencode/<name>/home`;
3. builds `CGO_ENABLED=0` Go, backs up `src-tauri/target/debug/envkey-cli`,
   replaces it with the Go build, and moves the TS `envkey-cli.js` /
   `envkey-core.js` bundles aside for the run;
4. launches the debug app under Xvfb with sandbox `HOME`/`XDG_*`, reads the
   sidecar-spawned core's `/proc/<pid>/environ` to prove `HOME=<sandbox>`, and
   drives Staging → read vars → edit `PARITY_KEY3` → commit with `xdotool`;
5. connects a second client to `:19048` and writes/commits `PARITY_KEY2` as a
   `cli` client; the open UI must receive and apply the WS `diffs` frames
   (asserted from the forwarded UI console log and the post-change screenshot);
6. kills the app **before** the core, restores the TS sidecar and bundles,
   re-hashes the real config, and fails if any core listener remains.

Prerequisites are the same as the UI-session harness plus a debug Tauri build
newer than `src-tauri/src/core_proc.rs` (the app must contain the
HOME-preserving spawn) and `xdotool`/`scrot`. Host quirks: system cargo needs
`PKG_CONFIG_PATH=/usr/lib/x86_64-linux-gnu/pkgconfig:/usr/share/pkgconfig`,
and the app is driven on Xvfb because the interactive session denies screenshot
access.

Known gaps after this session: state persistence after actions, fresh-device
bootstrap (`sign-in`/`accept-invite` are TS-only), and the WS frames the Go core
does not emit. `update` is a full-state refetch trigger emitted by the TS
background refresh loop (not ported), so account additions/removals from that
loop reach the open UI only after a reconnect; `envActionStatus`/`importStatus`
are progress frames. The desktop session starts from the committed post-invite
device state; no CLI sign-in runs.

## Drop-in gate: TS-registered state → Go CLI (task 6.3)

`dropin_gate.sh` is the release gate for the CLI swap: a device registered by
the frozen TS CLI must accept the Go CLI with no re-login or re-registration.

```
scripts/parity/dropin_gate.sh [--artifact-dir DIR] [--key FILE] [--out DIR] [--keep]
```

It restores the seed snapshot, registers the sandbox device with the TS CLI
(`accounts accept-invite`, the same state the corpus uses), stops the TS core,
and installs the Go CLI with the 5.3 installer from a local signed-artifact
mirror (`ENVKEY_CLI_BASE_URL`). The installer replaces the TS `envkey` wrapper;
`minisign` must be installed in the container (the script apt-installs it).
It then asserts the Go CLI's identity, reads, write + commit + read-back after
a core restart, the `envkey` symlink, and that both config files are
byte-identical before/after. The real host config is hashed before/after and
never mounted; the container has its own network namespace.

Without `--artifact-dir` the script builds and signs a linux/amd64 artifact
from the checkout (`scripts/release/build_cli_artifacts.sh`), so it needs the
fork minisign key (`--key`, `MINISIGN_SECRET_KEY_FILE`, or
`~/.minisign-envk/envk-fork.sec`). `--artifact-dir dist` uses an existing
signed build. The gate found and fixed a real gap: cold core-backed commands
did not auto-start the core the way the TS CLI does (see
`docs/drop-in-gate.md` for the checklist, evidence summary, and the
PENDING-HOST macOS/Windows reasoning).
