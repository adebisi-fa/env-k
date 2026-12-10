# cli-commands Specification

## Purpose

Defines the behavior contract for the envk command-line tool: parity with the frozen 2.5.0 TS CLI over the corpus-gated command surface, state compatibility across the swap, and static-binary distribution.

## Requirements

### Requirement: Corpus-gated command parity
The Go CLI SHALL implement the 2.5.0 TS CLI behavior covered by the parity corpus: the 21 command groups and 58 replay cases recorded under `scripts/parity/fixtures`, with equivalent output, exit codes, and `--json` machine-readable mode. Write-path crypto SHALL cover the ported core tiers (rotation, grants, invites, recovery, keygen, env/role creation, org archive import/export), gated by TS-generated fixtures and the org-import oracle.

#### Scenario: Differential command run
- **WHEN** the same corpus-gated command runs against the same API state on the TS 2.5.0 CLI and the Go CLI
- **THEN** stdout, exit code, and JSON payload are equivalent per the parity fixtures

#### Scenario: Write-path crypto is gated
- **WHEN** a ported write-path action wraps keys, seals blobs, or exports/imports an archive
- **THEN** its crypto payload matches a TS-generated fixture or the TS org-import replay

#### Scenario: Unknown command
- **WHEN** a user runs a command group that does not exist
- **THEN** the CLI prints usage and exits non-zero, matching TS behavior

### Requirement: Unported surface fails explicitly
Capabilities outside the corpus-gated surface SHALL fail non-zero with an explicit error, and SHALL be documented as unported in `public/app/client/cli/README.md`; they must never silently behave differently from the TS CLI.

#### Scenario: Unported capability used
- **WHEN** a user runs an unported capability: `--cli-envkey`/`CLI_ENVKEY`, `completion install`/`uninstall`, `core report-error`, `hosts destroy`, the interactive `init` create flow, `versions show`/`revert`/`diffs`/`commit-diffs`, `accounts accept-invite`, a local-override path, an alias for an unported command, or another unported member of a gated group (such as `apps delete`, `blocks connect`, `branch delete`, `teams add-member`, `users invite`, `devices authorize`)
- **THEN** the CLI exits non-zero with an explicit error instead of silently doing something else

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
