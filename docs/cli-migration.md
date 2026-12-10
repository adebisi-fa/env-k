# Migrating from the TypeScript CLI

The envk CLI is now a Go program. It replaces the TypeScript CLI 2.5.0 that
earlier EnvKey/envk installations shipped, and targets the same behavior for
the ported command surface (the 58-case parity corpus gates it).

## Drop-in swap

Your existing install keeps working:

- the same config directory (`$XDG_CONFIG_HOME/envkey` or `~/.config/envkey` on
  Linux, `~/Library/Preferences/envkey` on macOS, `%APPDATA%\envkey\Config` on
  Windows);
- the same device key and keystore (the OS keyring on macOS/Windows, the conf
  fallback file on Linux);
- the same org and account state.

There is no re-login and no re-registration. A device registered by the
TypeScript CLI is read as-is. After replacing the binary:

```bash
envk --version
envkey --version
envk whoami
```

Both names print `2.5.0`, and `whoami` prints the account and device that were
already registered on the machine. Commands that need the core process start one
if none is running (adopting a compatible 2.5.0 core that is already running),
just like the TypeScript CLI, so a desktop-managed core does not need a restart.
The Linux gate for this is `scripts/parity/dropin_gate.sh`; see
[drop-in-gate.md](drop-in-gate.md).

## Binary identity

The Go CLI binary is `envk`. The curl installer installs it under that name and
also provides `envkey` beside it — a symlink, or a copy on git-bash, where
symlinks are unreliable. The desktop startup installer installs the bundled
CLI as `envkey` only, in `~/bin`, and does not edit `PATH`; add `~/bin` if the
app prompts that it is missing, otherwise desktop users may not have `envkey`
(and never `envk`) on `PATH`. Every documented command uses `envk`; `envkey`
behaves identically for CLI use.

**Name collision with the desktop app.** The desktop GUI application's own
binary is also named `envk`. Launch the app from the app menu; on a machine
where the CLI's install directory (for example `~/bin`) precedes the app on
`PATH`, the CLI can shadow the GUI binary name. The CLI is always reachable as
`envkey`. A later change will rename the GUI binary (for example
`envk-desktop`); this change does not rename it.

## What changed

- Static Go binary: no Node.js runtime and no `keytar` native module at run
  time.
- A much smaller release artifact than the pkg-packaged TypeScript CLI.
- The core process is the Go implementation managed by `envk core ...`. It
  binds 127.0.0.1 only and speaks the same loopback HTTP protocol, so the HTTP
  clients are unchanged.
- Same `--json` auto mode, output shapes, config files, and crypto. Exit codes
  match on the ported non-interactive paths; interactive prompts are not ported
  yet. Commands that prompt in the TypeScript CLI exit 1 instead: `envs commit`
  without `--json` prints its pending changes, while others (for example
  `apps create` with no name) exit 1 without pending output.
- State writes are TypeScript-compatible and proven both directions: the core
  persists the same encrypted `local-state` file, a `local-state` written by Go
  decrypts with the TS reader, pending edits survive a core restart, and a
  committed edit does not come back after a restart.
- CLI-key authentication is not ported. `--cli-envkey` and `CLI_ENVKEY` fail
  before any command work ("CLI-key authentication is not supported in this
  build; use a user account") instead of silently authenticating.
- Write-path crypto is wired for the recorded session and the ported core
  tiers: env fetch/edit/commit, key rotation (`REENCRYPT_ENVS`), invites and
  device grants, recovery keys (`CREATE`/`LOAD`/`REDEEM`), app/block/environment
  creation and environment-role updates, server/local/CLI key generation,
  access grants/connections, and org archive export/decrypt/import
  (`EXPORT_ORG`/`DECRYPT_ORG_ARCHIVE`/`IMPORT_ORG`). Keysets, access params,
  signed payloads and recovery artifacts are gated by TS-generated fixtures,
  and the org-import phase machine is replay-identical to the TS oracle.
  The v1-upgrade trigger (`LOAD_V1_UPGRADE`/`V1_CLIENT_ALIVE`) and self-hosted
  deployment (`DEPLOY_SELF_HOSTED`) remain unported; `START_V1_UPGRADE` handles
  the UI action when v1 data is already loaded.

## What is not in this release

The unported subcommands are listed in the
[cli-go README](../public/app/client/cli/README.md#unported-in-this-release):
`completion install`/`uninstall`, `core report-error`, `hosts destroy`, the
interactive `init` create-app flow, most `versions` subcommands, and the
top-level aliases for unported commands (`sign-in`, `sign-out`,
`accept-invite`, `lock`, `unlock`, `pending`, `reset`, `checkout`, `invite`,
`authorize-device`). Local overrides (`--local-override`/`--override-user`) are
rejected until locals are ported; missing positionals fail instead of prompting.

Supported targets in this release: linux/amd64, darwin/amd64, darwin/arm64, and
windows/amd64. **linux/arm64 and windows/arm64 are not built.**

## Installing a signed release

Release artifacts are produced by `.github/workflows/cli-release.yml` on a
`cli-v<ver>` tag and attached to that GitHub Release:

```
envk_<ver>_<os>_<arch>.tar.gz
envk_<ver>_<os>_<arch>.tar.gz.minisig
```

**No `cli-v*` release has been published yet**, so the installer's default URLs
404 today. Once the first release is published:

```bash
curl -fsSL https://env-k.dev/cli/install.sh | bash
```

Until then, build the CLI from source; see
[Build / run / test](../public/app/client/cli/README.md#build--run--test).

The installer requires [minisign](https://jedisct1.github.io/minisign/) and
verifies the tarball before extracting anything. Ubuntu 24.04+/Debian 12+ have
the package; if it is missing (Linux, macOS, or Windows Git Bash), the
installer fetches the pinned minisign 2.0.1 static binary from its official
release, verifies its SHA-256, and uses it for that run only (nothing
system-wide is installed). A failed checksum or an unsupported arch refuses the
install. The fork public key is
`minisign-fork.pub` (key id `5B0C12D37F8E6311`). To verify a manual download:

```bash
minisign -V -p minisign-fork.pub -m envk_2.5.0_linux_amd64.tar.gz
tar -xzf envk_2.5.0_linux_amd64.tar.gz envk
./envk --version
```

## The TypeScript CLI and envk-source

The frozen TypeScript CLI is no longer shipped — not as a standalone release and
not in the desktop bundle. Its source stays in the repo as the parity oracle
that the Go binary is tested against ([ci-cli-producers.md](ci-cli-producers.md)).
An old installed copy keeps working against the same state, but it receives no
fixes.

`envk-source` (upstream name `envkey-source`, kept as an alias) is separate and
unchanged. It remains the upstream 2.4.3 Go
binary fetched and verified by the desktop release tooling
(`scripts/release/fetch_sidecars.sh --source-only`); this migration does not
affect it.
