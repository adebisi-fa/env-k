# Spec Delta

## MODIFIED Requirements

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

## REMOVED Requirements

### Requirement: Unported surface fails explicitly

**Reason**: The ported surface is now complete; only capabilities requiring infrastructure absent from this fork remain unsupported, and they are covered by the new requirement below.

**Migration**: Use "Fork-unsupported infrastructure fails explicitly"; run the newly ported commands instead of relying on their unported errors.

## ADDED Requirements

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
