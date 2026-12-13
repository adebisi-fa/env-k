# Proposal

## Why

The Go CLI port froze a subset of the 2.5.0 TypeScript CLI and fails explicitly on
the rest. That was correct for the port's safety gate, but the fork now intends the
Go binary to be a full replacement: users still hit "not supported in this build"
for everyday commands (delete/invite/versions/pending/reset), for CLI-key auth, and
for local overrides. The docs also still repeat the port-time "not wired / not
proven" narrative, which the later 7.3 clusters superseded.

## What Changes

- Port the remaining TS CLI command surface: the commands and aliases listed in
  `cli-commands` that currently fail explicitly.
- **CLI-key authentication.** `--cli-envkey`/`CLI_ENVKEY` are accepted and
  authenticate through the already-ported `AUTHENTICATE_CLI_KEY` core action,
  taking precedence over signed-in account selection like the TS CLI.
- **Local overrides.** `envs show/set/commit --local-override/-l`,
  `--override-user`, `--override-for-user` and `versions list` locals work,
  including the pending-locals edit/commit path.
- **Interactive prompts.** A small terminal prompt layer (text, password,
  confirm, single-select) so commands that prompt in the TS CLI behave the same
  outside auto mode; auto mode (`--json`, `--cli-envkey`) still fails with the
  TS prompt error instead of reading stdin.
- **Full command surface**: accounts (accept-invite, sign-in/out, lock/unlock,
  passphrase/lockout/default-device/forget), apps (delete, duplicate, current,
  access revoke/update, list CLI keys), blocks (connect, disconnect, delete),
  branch (checkout, delete), cli-keys (rename, delete), completion
  (install/uninstall), devices (authorize/grant, revoke, grant-revoke,
  grants-list), envs (pending, reset), init create flow, local-keys
  (delete, renew), org (delete, settings lockout/passphrase), servers
  (delete, renew), teams (add/remove member, delete, list members/apps), users
  (invite, revoke, delete, update-role), versions (show, revert, diffs,
  commit-diffs), and the missing top-level aliases.
- **Docs.** Replace the stale port-time narratives in `README.md`,
  `public/app/client/cli/README.md`, `docs/cli-migration.md`,
  `docs/drop-in-gate.md`, and the CLI reference page with the post-port state.
- **BREAKING (intentional):** the explicit errors for the ported commands and
  `--cli-envkey` are removed; scripts that relied on them failing now run.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `cli-commands`: the "Unported surface fails explicitly" requirement is retired
  for every capability that can be implemented in this repository; the ported
  surface requirement grows to the full 2.5.0 command set, with CLI-key auth,
  local overrides, and interactive prompts specified as first-class behavior.
  Self-hosted AWS deployment tooling remains explicitly unsupported.

## Impact

- `public/app/client/cli/internal/cmd/**`: new command files, prompt package,
  auth and locals wiring, aliases.
- `public/app/client/cli/internal/coreproc/**`: locals state/commit payloads and
  version helpers reused from the existing versions port.
- `public/app/client/cli/internal/cliout/**`: output shapes for the new commands.
- Tests: new command tests plus a local-override round trip; parity fixtures for
  the newly ported non-interactive paths.
- Docs: root README, CLI README, migration/gate docs, docs-site CLI reference.
- Not in scope: self-hosted AWS deployment/destroy tooling (`hosts destroy`),
  the upstream `error-reports.envkey.com` upload, and
  `SIGN_IN_PENDING_SELF_HOSTED`; the fork has no infra package or cloud
  endpoint for them. They stay explicit errors documented as fork-unsupported.
