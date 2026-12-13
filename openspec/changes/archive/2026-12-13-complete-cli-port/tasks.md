# Tasks

## 1. Foundations

- [x] 1.1 Add `internal/prompt` with text, password (no echo via `golang.org/x/term`), confirm, and single-select prompts; verify with injected stdin/stderr tests covering each prompt type and EOF.
- [x] 1.2 Thread a prompt seam and auto-mode gate through `cmd.Options`: prompts only outside auto mode and only on a terminal; verify `--json`/`--json-pretty`/CLI-key runs exit with the TS auto-mode prompt error without reading stdin.
- [x] 1.3 Add a command-tree parity fixture (checked-in TS group/subcommand/alias/flag list) and a test asserting every entry exists in the Go command tree; verify the test fails when a command is removed.
- [x] 1.4 Wire `--cli-envkey`/`CLI_ENVKEY`: remove the pre-run rejection, sha256 lookup in `cliKeyAccounts`, `AUTHENTICATE_CLI_KEY` dispatch fallback, key precedence over accounts, auto mode, and `--account`/`--org` conflicts; verify tests for valid key, env fallback, invalid key, conflicts, and a dispatch under the key account.
- [x] 1.5 Update CLI-key docs (`README.md`, `cli/README.md`, `docs-site/.../cli.mdx`, `docs/cli-migration.md`) to describe supported key auth; verify no page still says it is unsupported.

## 2. Local overrides

- [x] 2.1 Add locals helpers: locals environment id `envParentId|userId`, user resolution (email/name/id, cli users), locals blob lookup, and `CanReadLocals`/`CanUpdateLocals` gates; verify unit tests for each resolution and denial path.
- [x] 2.2 Implement `envs show --local-override/-l` and `--override-user/-u`: fetch locals when stale and render through the show formatter; verify table/JSON output tests and a permission-denied test.
- [x] 2.3 Implement `envs set --local-override/-l` and `--override-user/-u`: dispatch `UPDATE_ENTRY_VAL` against the locals id; verify pending-locals state after set and that shared values are untouched.
- [x] 2.4 Implement `envs commit --local-override/-l` and `--override-for-user/-u`: commit only the pending locals ids; verify commit payload and that a shared pending edit is not committed.
- [x] 2.5 Implement `versions list --local-override/-l` and `--override-user/-u` using the locals id; verify versions output for a staged local override.
- [x] 2.6 Implement `envs pending` and `envs reset` (including `--local-override`/`--override-for-user`), matching TS output and reset scope; verify pending table/JSON and reset behavior for shared and local edits.
- [x] 2.7 Add an integration test: stage local override, restart core, show pending, commit, and verify shared value and TS-readable state; verify the test passes.
- [x] 2.8 Document local override usage in `public/app/client/cli/README.md`; verify each documented command runs as written in a test or script.

## 3. Version history

- [x] 3.1 Port `core/lib/client/versions.ts` replay/reconstruct/diff logic into `internal/coreproc/versions.go`; verify against TS-generated fixtures covering inheritance, overrides, deleted keys, entry-key filters, and negative/reverse versions.
- [x] 3.2 Implement `versions show [app-or-block] [environment] [version]` with branch support and inherited values; verify output table/JSON versus fixtures.
- [x] 3.3 Implement `versions diffs` and the separate `versions commit-diffs` command (`versions_diffs_commit`); verify diff output and commit diffs versus fixtures.
- [x] 3.4 Implement `versions revert` and `versions revert --commit`; verify staged pending changes and committed history entries.
- [x] 3.5 Handle stale `changesetsFetchedAt`/`envsFetchedAt` by dispatching `FETCH_ENVS` before computing; verify with a cleared-fetch-timestamp test.
- [x] 3.6 Document versions commands in the CLI README; verify the documented examples against the built binary.

## 4. Command groups

- [x] 4.1 `cli-keys rename` and `cli-keys delete` via `RENAME_CLI_USER`/`DELETE_CLI_USER`; verify payload and graph-update tests.
- [x] 4.2 `local-keys delete` and `local-keys regen`; verify delete dispatch and regen as delete+create with new key material.
- [x] 4.3 `servers delete` and `servers regen`; verify delete dispatch and regen semantics.
- [x] 4.4 `blocks connect`, `blocks disconnect`, and `blocks delete` via `CONNECT_BLOCKS`/`DISCONNECT_BLOCK`/`DELETE_BLOCK`; verify payload tests including key-set diffs.
- [x] 4.5 `branch checkout` and `branch delete`; verify checkout writes the branch `.envkey` selector and delete dispatches `DELETE_ENVIRONMENT`.
- [x] 4.6 `teams add-member`, `remove-member`, `delete`, `members`, `apps`; verify each dispatch or read output.
- [x] 4.7 `users invite`, `revoke-invite`, `delete`, and `update-org-role` via `INVITE_USERS`/`REMOVE_FROM_ORG`/`UPDATE_USER_ROLES`; verify invite payloads, revocation, and role updates.
- [x] 4.8 `devices authorize` (top-level `authorize-device`), `revoke-pending`, `pending`, and `revoke` via `APPROVE_DEVICES`/`REVOKE_DEVICE_GRANT`/`REVOKE_DEVICE`; verify payload tests.
- [x] 4.9 `apps delete`, `apps current`, and `apps cli-keys`; verify delete dispatch, detected-app output, and key listing.
- [x] 4.10 `apps revoke-access` and `apps update-access` (and confirm `grant-access` parity) via `REMOVE_APP_ACCESS`/`GRANT_APPS_ACCESS`; verify payload and permission tests.
- [x] 4.11 `apps duplicate` ported from `cli-ts/src/commands/apps_cmd/duplicate.ts`; verify duplicated envs/keys against a fixture.
- [x] 4.12 `org delete`, `org require-lockout`, and `org require-passphrase`; verify dispatch payloads and validation errors.
- [x] 4.13 Add tests for every group in this section following the existing `writes_test.go`/`*_parity_test.go` patterns; verify `go test ./internal/cmd/...` passes.

## 5. Accounts and aliases

- [x] 5.1 `accounts accept-invite` and the `accept-invite` alias: load invite/device grant, prompt for the token, accept, and print the account; verify against a canned core response including a bad token.
- [x] 5.2 `accounts sign-in`, `sign-out` (and `sign-in`/`login`/`authenticate`/`auth` aliases): email verification plus `CREATE_SESSION`, SAML/external session path, and sign-out; verify canned email and pending-session tests.
- [x] 5.3 `accounts lock`, `unlock`, `set-passphrase`, `set-lockout`, `set-default`, `set-default-device-name`, `forget`, and `device-settings` flags; verify dispatch payloads, password prompts, and that the passphrase never appears in output.
- [x] 5.4 Wire the remaining top-level aliases (`pending`, `reset`, `checkout`, `invite`, `authorize-device`) and confirm help ordering matches TS; verify the command-tree test covers them.
- [x] 5.5 Document account/alias commands in the CLI README; verify examples against the built binary.

## 6. Completion and init

- [x] 6.1 `completion install`/`uninstall` for bash/zsh/fish with managed rc blocks, idempotent replace, and explicit unsupported-shell errors; verify install/uninstall round trip in a temp `$HOME`.
- [x] 6.2 `init` create flow: prompt existing-vs-create, create the app through the existing `apps create` path, write `.envkey`, and print TS messages; verify both attach and create paths.
- [x] 6.3 `apps create` prompts for a missing name on a terminal and still fails in auto mode; verify both paths.
- [x] 6.4 Update the CLI README completion/init sections; verify the documented commands run.

## 7. Shared docs narrative

- [x] 7.1 Rewrite `public/app/client/cli/README.md` "Unported in this release" into "Fork-unsupported" (hosts destroy, report-error, pending self-hosted only) and list the now-ported surface; verify no stale "port pending" text remains (`grep -rn "port pending\|not supported in this build"`).
- [x] 7.2 Update root `README.md`, `docs/cli-migration.md`, and `docs/drop-in-gate.md` narratives for the full CLI surface and CLI-key auth; verify statements against the binary's `--help`.
- [x] 7.3 Update `docs-site/src/content/docs/reference/cli.mdx` flag/env tables and add the new commands; verify the docs build (or a markdown lint) passes.
- [ ] 7.4 Update `openspec/specs/cli-commands/spec.md` via the normal archive/sync flow after implementation; verify `openspec validate --strict` passes for the change.

## 8. Integration verification

- [x] 8.1 Run `env -u GOROOT go test ./...` in `public/app/client/cli`; verify all packages pass.
- [ ] 8.2 Run the parity corpus and the org-import oracle; verify zero diffs.
- [x] 8.3 Run the command-tree parity test against the TS command list; verify it passes.
- [x] 8.4 Build the binary and smoke-test one command per new group with `--json`; verify exit codes and JSON shape.

## Workflow follow-up

- Archive the change after review; archiving applies the `cli-commands` delta.
- Re-run the drop-in gate on Linux after archive.
- The org-import e2e (`scripts/parity/org_import_go.sh`) fails with `missing changesets symmetric key`; reproduced unchanged on a clean HEAD worktree, so it is a pre-existing regression outside this change and needs its own fix.
