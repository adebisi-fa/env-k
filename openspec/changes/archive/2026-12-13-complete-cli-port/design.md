# Design

## Context

The Go CLI already speaks to the Go core process over HTTP/WebSocket and keeps
the TS-compatible config/state files. The core process implements 134 of the 135
recorded UI actions, including every write the missing CLI commands need
(`DELETE_APP`, `DELETE_BLOCK`, `DISCONNECT_BLOCK`, `DELETE_ENVIRONMENT`,
`DELETE_CLI_USER`, `RENAME_CLI_USER`, `DELETE_LOCAL_KEY`, `DELETE_SERVER`,
`REMOVE_APP_ACCESS`, `CREATE_GROUP_MEMBERSHIPS`, `DELETE_GROUP_MEMBERSHIP`,
`INVITE_USERS`, `APPROVE_DEVICES`, `REVOKE_DEVICE`, `REVOKE_DEVICE_GRANT`,
`ACCEPT_INVITE`, `ACCEPT_DEVICE_GRANT`, `FORGET_DEVICE`, device
passphrase/lockout actions, and `AUTHENTICATE_CLI_KEY`). The gap is almost
entirely CLI-side: argument parsing, prompts, state reads, and output shapes.
Two areas are not thin wrappers: local overrides and version history.

`envs` state already includes locals blobs keyed by `envParentId|userId`, and
`FETCH_ENVS`/`COMMIT_ENVS` already accept locals ids. `PendingEnvUpdates` already
carries locals ids, and `pending_envs.go` already reports them. `versions list`
already reads decrypted changesets; `server/envimport.go` already contains a Go
port of the TS version replay used by org import, so the algorithms are proven
in-repo even though they are not shared with the CLI.

The fork has no `public/app/client/infra` package and no upstream cloud
endpoints, so `hosts destroy` (AWS CloudFormation destroy), `core report-error`
(upload to `error-reports.envkey.com`), and pending self-hosted deployment flows
cannot be implemented here.

## Decisions

### CLI-key auth is CLI wiring over an existing core action

Mirror `cli-ts/src/lib/auth.ts:38-53`:

1. `PersistentPreRunE` keeps auto-mode detection but stops rejecting the flag.
2. `initCoreMode` checks the CLI key before account selection (and before
   `detectedApp` shortcuts). It computes `sha256(key)`, reads
   `state.cliKeyAccounts[hash]` if present, otherwise dispatches
   `envkey/client/AUTHENTICATE_CLI_KEY` with `{cliKey}` and uses the returned
   `cliKeyAccounts[hash]`.
3. The returned auth is a `ClientCliAuth`; `accountIdOrCliKey` for every later
   dispatch is the raw key (the core hashes it to find the account), matching
   TS `auth.ts:112-115`.
4. `--cli-envkey` conflicts with `--account`/`--org` (yargs `conflicts` parity).
5. Auto mode is enabled by the key, so prompts fail as in TS.

No core change is needed; `authenticateCLIKey` is already implemented and tested.

### One prompt package, injected through Options

`internal/prompt` provides text, password, confirm, and single-select on
stdin/stderr. It is constructed only when auto mode is off and stdin is a
terminal; `--json`, `--json-pretty`, or a CLI key return the TS auto-mode prompt
error instead of reading stdin. Password input disables echo via
`golang.org/x/term` and never logs the value. Ctrl-C propagates as an
interrupt error that `cmd` maps to exit 1 before any dispatch. `Options` gains a
prompt seam so command tests script answers.

### Local overrides use existing locals ids and payloads

Local edits target the locals environment id `envParentId|userId`:

- `envs set --local-override` resolves the env parent/environment exactly like
  the shared path, checks `CanUpdateLocals`, then dispatches `UPDATE_ENTRY_VAL`
  with the locals id.
- `envs show --local-override`/`--override-user` checks `CanReadLocals`, reads
  the locals blob from `state.Envs` (fetching via `FETCH_ENVS` when stale), and
  renders it with the existing show formatter.
- `envs commit --local-override`/`--override-for-user` filters pending locals
  ids into `pendingEnvironmentIds` and commits through `COMMIT_ENVS`; reset
  drops the matching pending locals edits.
- `versions list --local-override` resolves the locals id and reuses the
  versions listing path.

Locals are never merged into shared values for display unless the TS command
does so; the local-override flags show/commit locals only.

### Version history is a client-side port of `versions.ts`

`internal/coreproc/versions.go` ports `core/lib/client/versions.ts`: filter
changesets by env parent/environment/entry keys, replay actions in order,
reconstruct an environment at a version with inheritance and overrides, and
compute diffs (add/update/delete) between the current value and a target
version. `versions show`, `versions diffs`, `versions revert`, and
`versions revert --commit` operate on the CLI's fetched `state.Envs`/
`state.Changesets`, dispatching `FETCH_ENVS` first when `changesetsFetchedAt`
is stale. Revert stages pending edits through `UPDATE_ENTRY_VAL`/`IMPORT_ENVIRONMENT`
(exactly as TS `versions_revert.ts` does); `--commit` then runs the normal commit
path. The existing `server/envimport.go` replay stays as the server-side oracle
for import; if its helpers can be lifted without behavior change they should be,
but duplication is acceptable over destabilizing import.

### Completion install edits shell rc files with managed blocks

`completion install [shell]` writes the cobra-generated completion script to the
user config directory and appends one delimited block (`# >>> envk completion >>>`
… `# <<< envk completion <<<`) to the shell rc file for bash/zsh/fish, chosen by
`--shell` or `$SHELL`. It is idempotent: an existing block is replaced, not
duplicated. `completion uninstall [shell]` removes the block. Unsupported shells
error explicitly. Windows shells are not supported (TS parity).

### Remaining commands are thin wrappers over the existing state and actions

Each missing command follows the already-ported command patterns:

- Find objects through the existing `Graph` helpers, apply TS authorization
  checks, dispatch the corresponding core action, and print the TS output shape
  with `cliout`.
- Delete/revoke flows that TS confirms interactively use the prompt package;
  auto mode requires `--yes` (added where TS relies on a confirmation prompt).
- `apps duplicate` and app access grant/update/revoke follow the TS payloads
  (`CREATE_APP` + generated env/keys, `GRANT_APPS_ACCESS`/`REMOVE_APP_ACCESS`),
  reusing the core's ported key wrapping.
- `init` create reuses the `apps create` path, writes `.envkey`, and prints the
  same messages; `apps create` gains its prompt when the name is missing.

### Fork-unsupported infrastructure stays explicit

`hosts destroy`, `core report-error`, and pending self-hosted sign-in keep
failing with an explicit "unsupported in this fork" error (different text from
"port pending"). They are listed in the CLI README as unsupported, not unported.
No other stub remains.

### Parity proof

- Command-tree test: a checked-in TS command list (groups, subcommands, aliases,
  flags) must be a subset of the Go command tree; failures name the missing
  path.
- Table tests per command for payload/authorization/exit codes, plus an
  end-to-end locals round trip and versions replay fixtures generated from the
  TS oracle (same approach as `scripts/parity/gen_keyset_fixtures.sh`).
- `go test ./...` and the existing parity corpus must stay green.

## Risks

- `versions.ts` replay edge cases (inheritance, deleted keys, reverse versions).
  Mitigate with TS-generated fixtures covering each case.
- Prompt behavior changes for existing commands (missing positionals currently
  fail). Keep auto-mode behavior identical; only terminal mode prompts.
- Locals authorization mistakes. Reuse `CanReadLocals`/`CanUpdateLocals` and add
  negative tests.
- Shell rc edits are destructive. Use managed blocks, backup on write, and test
  idempotency.
