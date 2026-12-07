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

## Easy integration

Check out the [integration quickstart](https://docs-v2.envkey.com/docs/integration-quickstart).

The cross-platform [envkey-source](https://docs-v2.envkey.com/docs/envkey-source) tool works with any language and offers the most integration options.

Integrating with envkey-source is as easy as:

```bash
$ envkey-source -- any-shell-command
# That's it! Your command runs with the latest environment variables.
```

Language-specific wrappers are also available for:

- [Node.js](https://github.com/envkey/envkey/tree/main/public/sdks/languages-and-frameworks/node)
- [Python](https://github.com/envkey/envkey/tree/main/public/sdks/languages-and-frameworks/python)
- [Go](https://github.com/envkey/envkey/tree/main/public/sdks/languages-and-frameworks/go)
- [Ruby](https://github.com/envkey/envkey/tree/main/public/sdks/languages-and-frameworks/ruby)
- [PHP](https://github.com/envkey/envkey/tree/main/public/sdks/languages-and-frameworks/php)

## Why envk?

- Open source, cross-platform, language-agnostic, end-to-end encrypted with NaCl.

- Set environment variables + manage apps, environments, branches, servers, people, devices, and access control **all in one place.**

- User-friendly UI + developer-friendly CLI.

- Easy integration wherever you need it.

- Self-hosted: run the server on your own infrastructure.

- Version control, audit logs, re-usable blocks, branches, environment inheritance, customizable environments, local development environments, change hooks, device-based auth, OS keyring integration, and more.

## Install

Fork installers (the envk desktop app, CLI, and `envkey-source`) will be published as fork release artifacts. The CLI is a Go build: `.github/workflows/cli-release.yml` builds, signs and publishes `envk_<ver>_<os>_<arch>.tar.gz` plus a detached `.minisig` (linux/amd64, darwin/amd64, darwin/arm64, windows/amd64) to the fork's GitHub Releases when a `cli-v<ver>` tag is pushed. The installer only supports those four targets; Linux/Windows ARM64 are not in this release.

```bash
curl -fsSL https://raw.githubusercontent.com/adebisi-fa/env-k/main/public/app/client/cli/install.sh | bash
```

The installer requires [minisign](https://jedisct1.github.io/minisign/) and verifies the tarball against the fork key (`minisign-fork.pub`, key id `5B0C12D37F8E6311`) before extracting anything. It installs `envk` and creates the `envkey` alias next to it (a symlink, or a copy on git-bash). `ENVKEY_CLI_VERSION` and `ENVKEY_CLI_BASE_URL` override the version and the release download root.

> [!WARNING]
> **TBD fork releases:** no `cli-v*` release has been published yet (no tag has been pushed), so the default URLs 404 today. Until the first release is published, either [build from source](#development) or use the final upstream release of `envkey-desktop` from [envkey/envkey releases](https://github.com/envkey/envkey/releases) (frozen — upstream is no longer releasing).

The first time you open the app, the [CLI](https://docs-v2.envkey.com/docs/cli-overview) and the [envkey-source](https://docs-v2.envkey.com/docs/envkey-source) integration tool will also be installed for you. Both can also be installed individually on a server.

Here's a [quick overview on verifying releases with minisign](https://docs-v2.envkey.com/docs/verifying-releases).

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
