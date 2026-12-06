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
  cases.json     case matrix: argv (+ optional stdin/env/cwd) per command group
  capture.sh     one capture run: reset DB to snapshot -> sandboxed TS CLI -> fixtures
  run_cases.js   runs inside the capture container (core proc + accept-invite + cases)
  normalize.js   scrub rules + manifest generation
  verify.sh      determinism (two runs byte-identical) + state-isolation proof
  fixtures/      the corpus: manifest.json + <group>/<case-id>/{spec.json,stdout.txt,stderr.txt,exit-code}
  .state/        gitignored: seed.json (invite tokens) + seed.sql (DB snapshot) + api.pid
```

## Command groups (derived from source, not force-fit to 39)

Authoritative list = top-level command registrations in
`public/app/client/cli/src/commands/index.ts` (21 imports). The plan text said
"39 command groups"; per controller ruling the real count is documented
instead: **21 groups** (20 command groups + the `aliases` group of top-level
alias commands). Leaf subcommands: 88 under `*_cmd/` dirs plus standalone
`init`, `logs`, `completion`.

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
`start_api_community_dev` runs) with two Linux adaptations, applied without
editing the Mac-oriented harness scripts:

1. the nginx proxy conf inside the ephemeral `nginx-https-local` container
   gets `proxy_pass http://host.docker.internal` rewritten to the docker
   bridge gateway IP (Linux docker does not resolve `host.docker.internal`
   via nginx's resolver);
2. `127.0.0.1 localdev-community.envkey.com` is appended to `/etc/hosts`
   (needed by the host-side seed script; sudo, idempotent).

Health evidence: `curl http://localhost:3014/` -> `API OK` and
`curl -k https://localdev-community.envkey.com:2999/` -> `API OK`.
(The brief said API on :3000; the repo's `.env` actually uses `EXPRESS_PORT=3014`
behind the :2999 HTTPS proxy — and :3000 is occupied on this host.)

## Seeded state (synthetic, fixed names)

`seed.ts` mirrors `public/app/tests/__tests__/helpers/auth_helper.ts`
(`registerWithEmail`) using the same in-process engine as the jest suite
(`public/app/test_core`), with fixed identities:

- org `Parity Org`, owner `parity-owner@parity.local` (device `seed-device`)
- app `parity-app` (envs committed on development/staging/production)
- block `parity-block`, team `parity-team`
- invited **Org Admin** `parity-admin@parity.local` — the CLI sandbox identity;
  invite + encryption tokens land in `.state/seed.json`

The DB is snapshotted (`mysqldump`) after seeding; **every capture run restores
the snapshot first**, so runs see fresh equivalent API state.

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

## Capture + determinism

```
scripts/parity/capture.sh [OUT_DIR]   # default fixtures/
scripts/parity/verify.sh              # two runs -> diff -> must be empty
```

Per case the harness records `spec.json` (argv/stdin/env/cwd), `stdout.txt`,
`stderr.txt`, `exit-code`. Container env: `NO_TTY=1 TERM=dumb NO_COLOR=1
COLUMNS=100` (deterministic width, no spinner frames, no ANSI), stdin closed
(prompts fail fast rather than hang), per-case timeout 90 s.

Determinism bar: two `capture.sh` runs against fresh equivalent API state
(snapshot restore) produce **byte-identical** fixtures after normalization.

### Scrub rules (applied by normalize.js, in order)

| rule | matches | replaced with |
|------|---------|---------------|
| home-path | `/sandbox` | `<home>` |
| uuid | any UUID (org/user/device/app/env/branch ids) | `<uuid>` |
| iso-timestamp | `2026-01-01T00:00:00.000Z` | `<timestamp>` |
| datetime | `2026-01-01 00:00[:00]` | `<timestamp>` |
| date | `2026-01-01` (archive filenames) | `<date>` |
| epoch-ms | 13-digit epoch | `<epoch-ms>` |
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

### Encrypted blobs / key bundles

EnvKey encrypts each object with per-branch random key material, so raw
encrypted blobs are **not** reproducible across seeds. The corpus therefore
captures the **plaintext-equivalent + ids** (decrypted env values via the CLI
read paths, key ids as `<uuid>`/`<hash>` placeholders), and any encrypted
material that does surface (recovery keys, cli keys, local keys, server
ENVKEYs) is scrubbed to `<envkey>`/`<encryption-token>`/`<secret>` per the
rules above. The Go port must reproduce the same scrubbed plaintext-equivalent
output; byte-level encryption parity is explicitly out of scope (random keys).

## Coverage (21 groups / 35 cases)

One meaningful case per group at minimum; write commands exercised on the
seeded state; several groups carry an extra read or write case. See
`fixtures/manifest.json` (authoritative) and `cases.json` (matrix).

| group | cases | notes |
|-------|-------|-------|
| accounts | list, device-settings | signed-in sandbox device |
| aliases | show | top-level `show` alias |
| apps | list, create, collaborators | create is a write on the throwaway API |
| archives | export | writes org archive inside sandbox |
| blocks | list, create | `list` captures a 2.5.0 bundle crash (see below); create is the meaningful case |
| branch | list, create | create then list ordering is matrix order |
| cli-keys | list, create | create hits 2.5.0 `-1` device-limit check (see below) |
| completion | check | needs `.bashrc` in sandbox HOME (harness provides) |
| core | status | sandbox core process (isolated container) |
| devices | list | owner + sandbox device |
| envs | list, show, set, commit, export | write path: set + commit |
| hosts | resync-failover | community API: no handler (error path) |
| init | attach-app | attaches seeded app in a fresh workdir |
| local-keys | list, create | key material scrubbed |
| logs | host-logs | community API rejects payload (error path) |
| org | settings | Org Owner invite required |
| rbac | org-roles, app-roles, environment-roles | |
| servers | list, create | server ENVKEY scrubbed |
| teams | list | community API: list works, create has no handler |
| users | list | owner + invited admin/basic |
| versions | list | seed commit history |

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
  `logs` is still covered because the TS output (empty totals JSON + error) is
  the oracle behavior.

## Stack bring-up evidence

```
$ curl -s http://localhost:3014/                       -> API OK
$ curl -sk https://localdev-community.envkey.com:2999/ -> API OK
$ scripts/parity/verify.sh
DETERMINISM OK: two capture runs byte-identical
STATE ISOLATION OK: real ~/.envkey + ~/.config/envkey checksum unchanged before/after
```


## Replay contract for the Go port (task 1.3)

A Go binary replays the corpus by:

1. same stack: `up.sh` + restore `.state/seed.sql` (same seeded state);
2. same sandbox: fresh container (or fresh netns with free 19047/19049) with
   fresh `HOME`, pointed at `localdev-community.envkey.com:2999`
   (equivalent of `ENVKEY_CLOUD_PROD_HOST`), mkcert CA trusted;
3. same setup: sign in a fresh device `parity-device` with `.state/seed.json`
   invite tokens (Go equivalent of `accounts accept-invite`);
4. for each `fixtures/<group>/<case>/spec.json`: run the Go binary with the
   same argv/stdin/env/cwd, apply the **same normalize.js scrub rules** to its
   output, and diff against `stdout.txt`/`stderr.txt`/`exit-code`.

CI note: the container approach is CI-portable (docker + repo mount +
`--add-host host-gateway`); the `/etc/hosts` + host seed steps only apply to
the host-side seeding, which CI can replace by running `seed.ts` in the same
container network.

## Adding cases

Append to `cases.json` (`{group, id, argv, stdin?, env?, cwd?}`; `{{seed.*}}`
placeholders substitute from `.state/seed.json`, `cwd: "{{workdir}}"` = fixed
per-case sandbox workdir), run `capture.sh` + `verify.sh`, commit regenerated
`fixtures/`.
