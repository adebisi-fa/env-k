# envk

> fork of [envkey/envkey](https://github.com/envkey/envkey)

End-to-end encryption for app secrets. Superpowers for managing config.

> [!NOTE]
> Upstream EnvKey wound down its hosted EnvKey Cloud service on February 1st, 2025. envk is an independent fork that continues the self-hosted tooling.

- Protects API keys and other secrets.

- Live reload for environment variables.

- Fixes configuration sprawl and sloppy secrets management.

- Prevents config bugs and saves countless engineer-hours.

![EnvKey UI](https://user-images.githubusercontent.com/545350/150350438-44ff380c-c346-41d0-8e39-f41e9ad73110.png)

![EnvKey CLI](https://user-images.githubusercontent.com/545350/150350715-c7c1ca15-ac37-406c-bc29-c8d922542d2f.gif)

## Documentation

The [envk documentation site](docs-site/) explains the architecture, the
end-to-end encryption boundary, the client components, and the compatibility
rules that keep existing EnvKey tooling working. It is an Astro Starlight site;
preview it with:

```bash
npm run docs:dev
# or: cd docs-site && npm install && npm run dev
```

## Easy integration

Check out the [integration quickstart](https://docs-v2.envkey.com/docs/integration-quickstart).

The cross-platform [envkey-source](https://docs-v2.envkey.com/docs/envkey-source) tool works with any language and offers the most integration options.

Integrating with envkey-source is as easy as:

```bash
$ envkey-source -- any-shell-command
# That's it! Your command runs with the latest environment variables.
```

Language-specific wrappers are also available for:

- [Node.js](https://github.com/adebisi-fa/env-k/tree/main/public/sdks/languages-and-frameworks/node)
- [Python](https://github.com/adebisi-fa/env-k/tree/main/public/sdks/languages-and-frameworks/python)
- [Go](https://github.com/adebisi-fa/env-k/tree/main/public/sdks/languages-and-frameworks/go)
- [Ruby](https://github.com/adebisi-fa/env-k/tree/main/public/sdks/languages-and-frameworks/ruby)
- [PHP](https://github.com/adebisi-fa/env-k/tree/main/public/sdks/languages-and-frameworks/php)

## Why envk?

- Open source, cross-platform, language-agnostic, end-to-end encrypted with NaCl.

- Set environment variables + manage apps, environments, branches, servers, people, devices, and access control **all in one place.**

- User-friendly UI + developer-friendly CLI.

- Easy integration wherever you need it.

- Self-hosted: run the server on your own infrastructure.

- Version control, audit logs, re-usable blocks, branches, environment inheritance, customizable environments, local development environments, change hooks, device-based auth, OS keyring integration, and more.

## Install

Fork installers (the envk desktop app, CLI, and `envk-source`) are published as fork release artifacts. The CLI is a Go build: `.github/workflows/cli-release.yml` builds, signs and publishes `envk_<ver>_<os>_<arch>.tar.gz` plus a detached `.minisig` (linux/amd64, darwin/amd64, darwin/arm64, windows/amd64) to the fork's GitHub Releases when a `cli-v<ver>` tag is pushed. The installer only supports those four targets; Linux/Windows ARM64 are not in this release.

Install latest published `cli-v*` release with:

```bash
curl -fsSL https://env-k.dev/cli/install.sh | bash
```

The installer requires [minisign](https://jedisct1.github.io/minisign/) and verifies the tarball against the fork key (`minisign-fork.pub`, key id `5B0C12D37F8E6311`) before extracting anything. It installs `envk` and creates the `envkey` alias next to it (a symlink, or a copy on git-bash). The version defaults to the newest `cli-v*` GitHub release, resolved from the releases API; `ENVKEY_CLI_VERSION` pins explicitly and `ENVKEY_CLI_BASE_URL` overrides the release download root.

> [!NOTE]
> **Fork release:** `cli-v2.8.3` is published with signed artifacts. The installer resolves the newest `cli-v*` release; pin with `ENVKEY_CLI_VERSION` when reproducibility matters. The upstream release line remains frozen.

The first time you open the app, the [CLI](https://docs-v2.envkey.com/docs/cli-overview) and the [envk-source](https://docs-v2.envkey.com/docs/envkey-source) integration tool are installed for you: `envk` and `envk-source` land in `~/bin`, each with its `envkey` / `envkey-source` compat alias beside it. The installer does not edit `PATH`, so add `~/bin` if the app prompts that it is missing. The curl installer above installs `envk` and adds the `envkey` alias. Both tools can also be installed individually on a server.

Here's a [quick overview on verifying releases with minisign](https://docs-v2.envkey.com/docs/verifying-releases).

## CLI

The CLI this repo releases is the Go build in [`public/app/client/cli`](public/app/client/cli/README.md). Released binaries report their `cli-v<version>` tag (`2.8.3` currently); unstamped local builds default to `2.5.0`, the frozen TS/core compatibility baseline. The desktop app itself is 3.0.0. The CLI binary is named `envk`; the curl installer also puts an `envkey` alias beside it (a symlink, or a copy on git-bash). Desktop installs expose only `envkey`.

> [!NOTE]
> **`envk` name collision.** The desktop GUI application's own binary is also named `envk`. Launch the app from the app menu; on a machine where the CLI's install directory precedes the app on `PATH`, the CLI can shadow the GUI binary name. The CLI is always reachable as `envkey`, and every command below works with either CLI name.

Coming from the TypeScript CLI? [docs/cli-migration.md](docs/cli-migration.md) covers the drop-in swap (same config directory and device state, no re-login) and what is not in this release.

Command groups (21, matching the original CLI): `accounts`, `apps`, `archives`, `blocks`, `branch`, `cli-keys`, `completion`, `core`, `devices`, `envs`, `hosts`, `init`, `local-keys`, `logs`, `org`, `rbac`, `servers`, `teams`, `users`, `versions`, plus top-level aliases (`show`, `set`, `commit`, `export`, `import`) and the fork-only `whoami`.

Notable commands:

| task | command |
|---|---|
| identity | `envk whoami` |
| accounts | `envk accounts list`, `envk accounts device-settings` |
| config | `envk envs ls <app>`, `envk envs show <app> <env>`, `envk envs set`, `envk envs commit`, `envk envs export`, `envk envs import` |
| apps and branches | `envk apps list`, `envk apps collaborators`, `envk branch list`, `envk branch create` |
| automation | `envk logs --auth`, `envk archives export`, `envk cli-keys list` |

**Core process.** The CLI talks to a local core process. `envk core start|stop|status|restart` manages it; the desktop app starts it for you, while headless use starts it once:

```bash
envk core start
```

`envk core token` prints the keyring-backed pairing token for the core's opt-in token auth mode (`ENVK_CORE_AUTH_MODE=token`). That mode is a seam for future browser access, disabled by default, and is not a supported deployment in this change.

Device state lives in the original CLI's config directory — `$XDG_CONFIG_HOME/envkey` or `~/.config/envkey` on Linux, `~/Library/Preferences/envkey` on macOS, `%APPDATA%\envkey\Config` on Windows — with the device key in the OS keyring (macOS/Windows) or the Linux keystore fallback file. A device registered by the TypeScript CLI is read as-is.

State writes are TypeScript-compatible: the core process persists the same encrypted `local-state` file and crypto envelope, so a pending edit survives a core restart and a committed edit cannot come back after a restart. The write-path crypto is wired beyond the recorded session: key rotation, invites and device grants, recovery keys, app/block/environment creation, key generation, access grants, and org archive export/import are ported and gated by TypeScript-generated fixtures. New top-level environments are created in the web/desktop UI; `envs set` edits existing environments only, matching the TypeScript CLI.

**Auto mode.** `--json` makes results machine-readable, disables prompts, and reports errors as `{"ok":false,"error":"..."}`. `--json-pretty` indents the same output; `--json-path` filters it. `--cli-envkey`/`CLI_ENVKEY` (the TypeScript CLI's access-key authentication) authenticate through the core process's `AUTHENTICATE_CLI_KEY` action and take precedence over signed-in accounts; they are mutually exclusive with `--account`/`--org`.

```bash
envk apps list --json
```

**Quickstart.** With an existing app named `my-app` and a `development` environment:

```bash
envk accounts list
envk envs ls my-app
envk envs show my-app development
envk envs set my-app development LOG_LEVEL=debug
envk envs commit my-app development --message "set LOG_LEVEL" --json
```

`envs set` stages a pending change and `envs commit` commits it. Auto mode (`--json`) is non-interactive; on a terminal the CLI prompts for missing names, choices, tokens, and passphrases, and asks before committing or resetting pending changes. App and environment names are positional; `envk init` writes a `.envkey` file for tools that detect the app from the current directory, and can create the app when one does not exist.

**Core-process lifecycle.**

```bash
envk core status
envk core restart
envk core stop
```

The Go CLI implements the full 2.5.0 command tree; only `hosts destroy`, `core report-error`, and pending self-hosted sign-in are fork-unsupported. See the [CLI README](public/app/client/cli/README.md#command-surface). The TypeScript CLI is no longer shipped; its source stays as the parity oracle.

## Docs

The upstream [docs](https://docs-v2.envkey.com), including a brief [getting started overview](https://docs-v2.envkey.com/docs/getting-started), remain online as historical reference. All docs-v2.envkey.com links in this README point to those upstream docs.

## Coming from v1?

Check out the [v1 migration overview](https://docs-v2.envkey.com/docs/migrating-from-v1)

## Security

Read the upstream [security overview](https://docs-v2.envkey.com/docs/security).

## Bugs

Please open an issue in this repository if you encounter a bug, even a small one.

## Discussion and Community

Use this repository's Discussions to ask a question, leave some feedback, ask for new features, or help out another envk user.

## License

All the code in this repo is free and open source under the MIT License.

The upstream EnvKey Cloud and Business Self-Hosted products included commercially licensed server-side extensions for battle-ready infrastructure and advanced user management.

## Contributing

Contributions to envk are welcome! Please feel free to start a discussion to share your ideas, and/or open a PR.

## Development

[Here's an overview on setting up a dev environment](https://docs-v2.envkey.com/docs/development) to work on envk.
