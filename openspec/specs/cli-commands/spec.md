# cli-commands Specification

## Purpose

Defines the behavior contract for the envk command-line tool: parity with the frozen 2.5.0 TS CLI over the corpus-gated command surface, state compatibility across the swap, and static-binary distribution.

## Requirements

### Requirement: Corpus-gated command parity

The Go CLI SHALL implement the 2.5.0 TS CLI command surface for every command that does not require infrastructure absent from this fork, with equivalent output, exit codes, and `--json` machine-readable mode. Parity SHALL be gated by the recorded corpus plus TS-generated fixtures for the newly ported paths. Write-path crypto SHALL cover the ported core tiers (rotation, grants, invites, recovery, keygen, env/role creation, org archive import/export), gated by TS-generated fixtures and the org-import oracle.

#### Scenario: Differential command run

- **WHEN** the same corpus-gated command runs against the same API state on the TS 2.5.0 CLI and the Go CLI
- **THEN** stdout, exit code, and JSON payload are equivalent per the parity fixtures

#### Scenario: Write-path crypto is gated

- **WHEN** a ported write-path action wraps keys, seals blobs, or exports/imports an archive
- **THEN** its crypto payload matches a TS-generated fixture or the TS org-import replay

#### Scenario: Unknown command

- **WHEN** a user runs a command group that does not exist
- **THEN** the CLI prints usage and exits non-zero, matching TS behavior

#### Scenario: Full command tree is functional

- **WHEN** a user runs any command, subcommand, or alias from the 2.5.0 command tree
- **THEN** the CLI performs that command's action or its documented fork-unsupported error, and never reports a ported capability as unported

### Requirement: State compatibility
The Go CLI SHALL read and write the same on-disk config directory, keyring entries, and `ENVKEY*` environment variables as the TS CLI, so an existing TS-CLI user can switch binaries without re-login or re-registration.

The Go core process SHALL persist state in the TS file-store format: the `local-state` key encrypted with the device key, the `STATE_PERSISTENCE_KEYS` proc subset, and account states reduced to `pendingEnvUpdates`, `pendingEnvsUpdatedAt`, and `pendingInvites`.

#### Scenario: Swap binaries on a registered machine
- **WHEN** a machine registered by the TS CLI runs the Go CLI for the first time
- **THEN** the Go CLI finds the existing registration and operates without prompting for login

#### Scenario: Pending edits survive a core restart
- **WHEN** an env edit is staged (`envs set`) and the core process restarts before commit
- **THEN** the pending edit is still present and a subsequent commit can apply it

#### Scenario: Committed edits do not resurrect
- **WHEN** the pending edit is committed and the core process restarts
- **THEN** no stale pending update is loaded from disk

#### Scenario: TS reads Go-written state
- **WHEN** the Go core writes the file store
- **THEN** the TS 2.5.0 reader (`file_store.ts` crypto and JSON parse) decrypts and reads it without conversion

### Requirement: Core process contract
The Go CLI SHALL provide a core process satisfying core-process-management (health, version reporting, keyring-backed auth) and the HTTP/WebSocket surface of the recorded UI session, plus the auth seam and support routes defined by `core-process-browser-access`.

#### Scenario: Desktop adopts Go core process
- **WHEN** the desktop app starts the Go core process
- **THEN** health checks, authenticated UI requests, version reporting, and the recorded UI session (`GET /state`, `POST /action` subset, WebSocket push) behave as specified in core-process-management

#### Scenario: Out-of-scope action fails closed
- **WHEN** a client posts an action outside the recorded UI-session subset
- **THEN** the core process responds with the documented structured not-implemented error and changes no state

### Requirement: Static binary distribution
The CLI SHALL be distributed as self-contained static binaries per platform (no Node.js or other runtime dependency), each accompanied by a fork-key signature verifiable with the project's minisign public key.

#### Scenario: Run on a clean machine
- **WHEN** the binary is copied to a machine with no Node.js installed
- **THEN** `envk --version` and normal commands run without any runtime install

#### Scenario: Cross-platform builds
- **WHEN** release CI builds the CLI
- **THEN** binaries for Windows, macOS (x86_64 + aarch64), and Linux are produced from one Go toolchain and signed

### Requirement: Core service installation
The CLI SHALL provide `core install-service` and `core uninstall-service` to
run the core process as a per-user service independent of the desktop shell:
a systemd user unit on Linux and a launchd LaunchAgent on macOS. The service
SHALL run `core serve`, write logs under `~/.envkey/logs/`, and installing
SHALL stop an already-running core so the service owns the ports.
Unsupported platforms SHALL fail with an explicit error.

#### Scenario: Linux install and boot start
- **WHEN** `core install-service` runs on Linux with lingering enabled
- **THEN** the systemd user unit is enabled and starts `core serve` at boot,
  and `/alive` responds without a login

#### Scenario: Uninstall
- **WHEN** `core uninstall-service` runs
- **THEN** the service is stopped and removed, the ports close, and a second
  uninstall still succeeds

#### Scenario: Unsupported platform
- **WHEN** `core install-service` runs on a platform without a supported
  service manager
- **THEN** it exits non-zero with an explicit error and writes nothing

### Requirement: Core auth mode selection
The CLI SHALL let `core start`, `core restart`, `core serve` and
`core install-service` select the core process auth mode with
`--auth-mode ua|token`. The flag SHALL override `ENVK_CORE_AUTH_MODE`, which
SHALL override the default `token`. The desktop shell SHALL start the core with
`ua` explicitly. An unknown mode SHALL exit non-zero with an explicit error.
Commands that spawn or install a core SHALL pass the resolved mode to it, and
an installed service SHALL keep the mode across restarts without relying on
the caller's environment.

#### Scenario: Flag wins over the environment
- **WHEN** `core start --auth-mode ua` runs with `ENVK_CORE_AUTH_MODE=token`
- **THEN** the spawned `core serve` runs in ua mode

#### Scenario: Environment fallback
- **WHEN** `core serve` runs with `ENVK_CORE_AUTH_MODE=ua` and no flag
- **THEN** the core serves in ua mode

#### Scenario: Default mode
- **WHEN** neither the flag nor the variable is set
- **THEN** the core runs in `token` mode

#### Scenario: Desktop requests the legacy contract
- **WHEN** the desktop shell starts the core
- **THEN** it passes `--auth-mode ua` and the UI keeps using its
  EnvKey-Client User-Agent

#### Scenario: Installed service persists the mode
- **WHEN** `core install-service` runs without a mode setting
- **THEN** the systemd unit or launchd plist starts `core serve` with
  `--auth-mode token`

#### Scenario: Invalid mode
- **WHEN** `--auth-mode` or `ENVK_CORE_AUTH_MODE` holds a value other than
  `ua` or `token`
- **THEN** the command exits non-zero with an explicit error and starts
  nothing

### Requirement: Core allowed-origins flag
The CLI SHALL let `core start`, `core restart` and `core serve` set the
token-mode browser origin allowlist with `--allowed-origins`, a comma-separated
list. A value without a scheme SHALL default to `https`, values SHALL be
lowercased and reduced to their origin (no trailing slash or path), and
`null`, non-http(s) schemes, or otherwise malformed values SHALL exit non-zero
before starting anything. When the flag is absent, `ENVK_CORE_ALLOWED_ORIGINS`
SHALL remain in effect. Commands that spawn a core SHALL pass the normalized
list to it.

#### Scenario: Scheme defaults to https
- **WHEN** `core start --allowed-origins localhost:5173` runs
- **THEN** the core allows `https://localhost:5173`

#### Scenario: Explicit http origin
- **WHEN** `core start --allowed-origins http://localhost:5173` runs
- **THEN** the core allows `http://localhost:5173` and not the https form

#### Scenario: Environment fallback
- **WHEN** no `--allowed-origins` flag is given
- **THEN** `ENVK_CORE_ALLOWED_ORIGINS` provides the allowlist

#### Scenario: Invalid origin
- **WHEN** the flag holds `null`, a non-http(s) scheme, or a malformed value
- **THEN** the command exits non-zero with an explicit error and starts
  nothing

#### Scenario: Spawn propagation
- **WHEN** `core start` or `core restart` spawns `core serve`
- **THEN** the child argv carries the normalized `--allowed-origins` list

### Requirement: Fork-unsupported infrastructure fails explicitly

Capabilities that require infrastructure absent from this fork SHALL fail non-zero with an explicit fork-unsupported error and SHALL be documented as unsupported in `public/app/client/cli/README.md`: `hosts destroy`, `core report-error`, and pending self-hosted deployments. No other command, flag, or alias SHALL fail as unported, and no capability SHALL silently behave differently from the TS CLI.

#### Scenario: Fork-unsupported capability used

- **WHEN** a user runs `hosts destroy`, `core report-error`, or signs in to a pending self-hosted deployment
- **THEN** the CLI exits non-zero with an explicit fork-unsupported error instead of silently doing something else

#### Scenario: Ported capability no longer fails

- **WHEN** a user runs a capability that previously failed as unported (for example `apps delete`, `envs pending`, `versions diffs`, or `--cli-envkey`)
- **THEN** the CLI performs the documented TS behavior

### Requirement: CLI-key authentication

When `--cli-envkey <key>` or `CLI_ENVKEY` is set, the CLI SHALL authenticate the key through the core process `AUTHENTICATE_CLI_KEY` action, use the resulting CLI account for subsequent actions in place of a signed-in user account, and enable auto mode. `--cli-envkey` SHALL conflict with `--account` and `--org`.

#### Scenario: Valid key works without a signed-in account

- **WHEN** `envk apps list --json` runs with `--cli-envkey <valid-key>` and no signed-in account on the device
- **THEN** the CLI authenticates the key and lists the key's permitted apps

#### Scenario: Environment variable fallback

- **WHEN** `CLI_ENVKEY=<valid-key>` is set and no `--cli-envkey` flag is given
- **THEN** the CLI authenticates the key exactly as with the flag

#### Scenario: Invalid key

- **WHEN** the key fails verification in the core process
- **THEN** the command exits non-zero with the core's authentication error and no action is dispatched under a user account

#### Scenario: Conflicting account flags

- **WHEN** `--cli-envkey` is combined with `--account` or `--org`
- **THEN** the CLI exits non-zero with an explicit conflict error before contacting the core process

#### Scenario: Auto mode

- **WHEN** a CLI key is supplied
- **THEN** output is machine-readable and prompts are disabled, matching the TS CLI

### Requirement: Local override editing

The CLI SHALL let a user read, stage, commit, and list local override values without changing shared environment values, matching the TS CLI: `envs show --local-override`/`-l` and `--override-user <user>`, `envs set --local-override`, `envs commit --local-override` and `--override-for-user <user>`, and `versions list --local-override`. Pending local overrides SHALL persist with pending environment edits across a core restart. Users SHALL only read or write locals they are authorized for.

#### Scenario: Stage and commit own local override

- **WHEN** `envs set my-app development FOO=bar --local-override` runs and then `envs commit --local-override` runs
- **THEN** the local override is stored for the current user, committed as a local change, and the shared environment value is unchanged

#### Scenario: Another user's overrides

- **WHEN** `envs show my-app development --override-user other@example.com` runs without locals read permission
- **THEN** the command exits non-zero with an explicit permission error and shows no override values

#### Scenario: Pending locals survive restart

- **WHEN** a local override is staged and the core process restarts before commit
- **THEN** the pending local override is still present and a later commit applies it

#### Scenario: Local override versions

- **WHEN** `versions list --local-override` runs
- **THEN** it lists versions of the current user's local overrides, matching `versions list` output for environments

### Requirement: Interactive prompts

Outside auto mode, commands that need a missing required argument or choice SHALL prompt on the terminal with text, password (no echo), confirmation, and single-select prompts. In auto mode (`--json`, `--json-pretty`, or a CLI key) the CLI SHALL NOT read stdin and SHALL exit non-zero with the TS auto-mode prompt error. An interrupt SHALL abort non-zero without staging or committing state.

#### Scenario: Missing argument prompts

- **WHEN** a command that requires a name runs on a terminal without that argument
- **THEN** it prompts for the value and continues with the entered value

#### Scenario: Password prompt hides input

- **WHEN** a passphrase is requested
- **THEN** typed characters are not echoed and the value is sent only to the core process

#### Scenario: Auto mode refuses to prompt

- **WHEN** a command needs interactive input while `--json` or a CLI key is active
- **THEN** it exits non-zero with the TS auto-mode prompt error and does not read stdin

#### Scenario: Interrupt aborts cleanly

- **WHEN** the user interrupts a prompt
- **THEN** the command exits non-zero and no pending edit or commit is staged

### Requirement: Version history operations

The CLI SHALL provide version history operations equivalent to the TS CLI: `versions show`, `versions list`, `versions diffs`, `versions commit-diffs`, and `versions revert`. Diffs SHALL be computed from the core's decrypted changesets and version reconstruction SHALL apply inheritance rules. Reverting SHALL stage pending changes; `versions revert --commit <n>` SHALL select the commit number to revert to.

#### Scenario: Show a historical value

- **WHEN** `versions show` runs for an environment and version
- **THEN** it prints the environment as of that version, including inherited values

#### Scenario: Diffs between versions

- **WHEN** `versions diffs` runs for one or more environments
- **THEN** it prints the changes applied between those versions matching the TS output

#### Scenario: Commit diffs

- **WHEN** `versions commit-diffs` runs for a commit number
- **THEN** it prints the diffs for that commit matching the TS output

#### Scenario: Revert stages changes

- **WHEN** `versions revert` runs for a version
- **THEN** the reverted values are staged as pending changes and are not committed

#### Scenario: Revert by commit number

- **WHEN** `versions revert --commit <n>` runs
- **THEN** the values at that commit are staged as pending changes

### Requirement: Core process token host routing

The Go core process SHALL route invite and device-grant load, accept, and external-auth requests to the API host encoded in the third underscore-separated token segment, regardless of whether the token starts with `i_` or `dg_`. It SHALL fail malformed tokens without making an API request.

#### Scenario: Device grant uses embedded host

- **WHEN** the core loads or accepts a `dg_` token whose base58 host segment decodes to `envkey.example.com`
- **THEN** it posts the API request to `https://envkey.example.com/action` and persists that host for the accepted device

#### Scenario: Invite uses embedded host

- **WHEN** the core loads or accepts an `i_` token whose base58 host segment decodes to `envkey.example.com`
- **THEN** it posts the API request to `https://envkey.example.com/action`

#### Scenario: Device grant external auth uses embedded host

- **WHEN** a device-grant token requires external authentication and the core starts or polls the external-auth flow
- **THEN** it uses the host decoded from that token rather than the default cloud host

#### Scenario: Malformed token makes no API request

- **WHEN** the token lacks a decodable third segment
- **THEN** the core returns a validation failure without contacting any API host

### Requirement: CLI-key authenticated actions

The Go core process SHALL authenticate API actions for CLI-key accounts with `cliAuthParams` signed over `[userId, orgId]` using the CLI-key account's stored private key. It SHALL store and use the account's bare API host for subsequent requests, including self-hosted hosts.

#### Scenario: Follow-up API action uses CLI-key auth

- **WHEN** a CLI key is authenticated and a subsequent API-backed action is dispatched with the raw CLI key as the account context
- **THEN** the request carries `cliAuthParams` for that CLI user and succeeds instead of failing authentication

#### Scenario: Self-hosted CLI-key host is preserved

- **WHEN** a CLI key embeds `-selfhosted.example.com`
- **THEN** the stored `hostUrl` is `selfhosted.example.com` and follow-up API requests are posted to `https://selfhosted.example.com/action`

#### Scenario: Cloud CLI-key default host

- **WHEN** a CLI key has no host suffix
- **THEN** the stored `hostUrl` is the bare default API host and follow-up requests use its HTTPS origin

### Requirement: Core process env decryption and fetch parity

The Go core process SHALL match the TypeScript core for env/changeset decryption and fetch behavior: keys-only LOAD_* responses SHALL decrypt without blobs, every `encryptedById` keyable SHALL be verified before decryption, graph-action env prefetch SHALL fetch only required stale keys with keys-only responses and include changeset requirements, and `changesetsFetchedAt` SHALL only be cleared for parents whose changesets were updated.

#### Scenario: Keys-only LOAD response

- **WHEN** `LOAD_INVITE`, `LOAD_DEVICE_GRANT`, or `LOAD_RECOVERY_KEY` returns env/changeset keys without blobs
- **THEN** the core decrypts the keys without requiring blobs and retains the decrypted env keys

#### Scenario: Untrusted encryptedBy keyable

- **WHEN** an env or changeset key names an `encryptedById` keyable whose trust chain cannot be verified
- **THEN** decryption fails without using that key, and failed LOAD_* flows leave no response graph/trust state behind

#### Scenario: Graph-action prefetch is keys-only

- **WHEN** a graph action needs env keys before wrapping
- **THEN** the core fetches only stale required env/changeset keys, sends `keysOnly`, and fetches changeset-only requirements as well

#### Scenario: No changesets returned

- **WHEN** an env fetch returns no changesets for a parent
- **THEN** `changesetsFetchedAt` for that parent is preserved rather than cleared

### Requirement: Core process unauthenticated action parity

The Go core process SHALL dispatch API actions whose TypeScript registration omits authentication without requiring an account context or token, and SHALL route them to `context.hostUrl` when supplied, else the known account's stored host, else the default API host.

#### Scenario: Email verification without account context

- **WHEN** the UI dispatches `CREATE_EMAIL_VERIFICATION` or `CHECK_EMAIL_TOKEN_VALID` with no `accountIdOrCliKey`
- **THEN** the core forwards the action unauthenticated instead of failing with `Action requires authentication.`

#### Scenario: Email verification honors context host

- **WHEN** an unauthenticated action is dispatched with a `context.hostUrl` override
- **THEN** the core posts the action to that host rather than the default cloud host

#### Scenario: Signed-out account host fallback

- **WHEN** an unauthenticated action is dispatched for an existing signed-out account without a `context.hostUrl`
- **THEN** the core posts it to the account's stored host

### Requirement: Core process create-session account resolution

The Go core process SHALL resolve `CREATE_SESSION` authentication and account-scoped state from the action payload's `accountId`, not from the request context's `accountIdOrCliKey`, and SHALL emit success or failure diffs for that payload account while preserving the request-context baseline.

#### Scenario: Sign-in without context account

- **WHEN** the UI dispatches `CREATE_SESSION` with `payload.accountId` and a valid `emailVerificationToken` but no `context.accountIdOrCliKey`
- **THEN** the core signs and sends the session request for that account and returns diffs updating the account token instead of failing with `Invalid account`

#### Scenario: Unknown payload account

- **WHEN** `CREATE_SESSION` names an account id absent from `orgUserAccounts`
- **THEN** the core fails with `Invalid account` and performs no API request

### Requirement: Core process stale-graph recovery

The Go core process SHALL recover from the API's `400 client graph outdated`
rejection for authenticated account actions the way the TypeScript core does:
wait up to 200ms of jitter, refresh the account session (`GET_SESSION`) or
re-authenticate a CLI key, then re-dispatch the action once. It SHALL NOT
recover custom-auth onboarding flows that have no session to refresh, and SHALL
surface the original conflict if the refresh fails or the retry conflicts again.

#### Scenario: Pending invitation regeneration after a concurrent change

- **WHEN** an `INVITE_USERS` dispatch receives `400 client graph outdated`
- **THEN** the core refreshes the session and re-dispatches the invitations once with the refreshed `graphUpdatedAt`, returning success

#### Scenario: CLI-key account refresh

- **WHEN** a CLI-key-authenticated action receives `400 client graph outdated`
- **THEN** the core re-authenticates that key and retries the action once

#### Scenario: Retry still conflicts

- **WHEN** the retried dispatch also receives `400 client graph outdated`
- **THEN** the core returns that conflict without a third attempt

#### Scenario: Onboarding flow

- **WHEN** an invite, device-grant, or recovery accept action conflicts
- **THEN** the core returns the original error without attempting a session refresh

### Requirement: Account API host switch command

The Go CLI SHALL provide `envk accounts set-host <host>` to repoint stored
organization accounts at a different API host, selecting one account with the
existing `--account`/`--org` rules or every account with `--all`, optionally
filtered by `--from <host>`. `--all` SHALL conflict with `--account`/`--org`, and
`--from` SHALL require `--all`. Human and `--json` output SHALL report each
account's old and new host.

#### Scenario: Single account migration

- **WHEN** a user runs `envk accounts set-host envk.example.com --account you@example.com`
- **THEN** that account's stored host becomes `envk.example.com` and the command reports the old and new host

#### Scenario: Bulk migration filtered by host

- **WHEN** a user runs `envk accounts set-host new.example.com --all --from old.example.com`
- **THEN** every stored account currently on `old.example.com` is updated and accounts on other hosts are left untouched

#### Scenario: Conflicting selectors

- **WHEN** `--all` is combined with `--account`, or `--from` is used without `--all`
- **THEN** the command exits non-zero without dispatching any change

### Requirement: API host normalization

The CLI and core SHALL store account hosts as bare `host[:port]` and accept an
optional `https://` prefix. Non-HTTPS schemes, paths, queries, fragments,
userinfo, and whitespace SHALL be rejected before any state is written.

#### Scenario: Invalid host rejected

- **WHEN** the host uses a non-HTTPS scheme or contains a path, query, fragment, userinfo, or whitespace
- **THEN** the command exits non-zero and no account is modified

#### Scenario: Accepted forms

- **WHEN** the host is `envk.example.com`, `envk.example.com:8443`, or `https://envk.example.com`
- **THEN** the stored value is the bare host without the scheme

### Requirement: Identity preservation on host switch

Changing an account's host SHALL keep its device key, account private key,
token, user/org/device ids, default-account selection, and pending local work,
and SHALL clear cached remote state (graph, trust roots, environments and
changesets, fetch timestamps) so the next action fetches from the new host.

#### Scenario: Cache cleared, identity kept

- **WHEN** an account moves to a new host
- **THEN** its token, keys, and ids are unchanged while cached graph and environment state are removed

#### Scenario: Unchanged host

- **WHEN** the requested host equals the account's current host
- **THEN** the core reports `changed: false` and clears no state

### Requirement: CLI-key host immutability

The core SHALL reject an account host switch for CLI-key accounts, whose API
host is embedded in the key string.

#### Scenario: CLI-key account

- **WHEN** the target account is a CLI-key account
- **THEN** the core returns an error and no state changes

### Requirement: Auto-generated local key replacement

The Go CLI SHALL treat `local-keys create --auto` (the envk-source path) as a
replacement: before creating the new key it SHALL revoke local keys with the
same app, environment, and name that are marked `autoGenerated`. Manual keys and
other names/environments SHALL be left untouched.

#### Scenario: Replacing a duplicate auto key

- **WHEN** an app/environment already has an `autoGenerated` local key with the same name and `local-keys create --auto` is dispatched
- **THEN** that key is deleted and exactly one new auto key is created

#### Scenario: Manual key preserved

- **WHEN** a manual local key shares the app/environment/name with an auto regeneration
- **THEN** the manual key is not deleted
