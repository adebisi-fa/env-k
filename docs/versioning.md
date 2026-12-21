# Versioning

One version is typed by a human per release: the tag. Everything else is
derived, and the proof is the built artifact.

## Tags

Each component releases on its own cadence with a prefixed tag:

| Tag | Component | Workflow | Artifact |
| --- | --- | --- | --- |
| `cli-v<X.Y.Z>` | `envk` CLI + core process | `cli-release.yml` | `envk_<ver>_<os>_<arch>.tar.gz` |
| `server-v<X.Y.Z>` | `envk-server` API server | `server-release.yml` | `envk-server_<ver>_<os>_<arch>.tar.gz` |
| `desktop-v<X.Y.Z>` | desktop app bundles | `desktop-release.yml` | installer bundles |
| `source-v<X.Y.Z>` | `envk-source` runtime fetcher | `source-release.yml` | `envk-source_<ver>_<os>_<arch>.tar.gz` |
| `web-ui-v<X.Y.Z>` | web UI static bundle | `web-ui-release.yml` | `envk-web-ui_<ver>.tar.gz` |

No bare `v*` tags: with five components shipping from one repo, an unprefixed
tag says nothing about what it releases.

Semver is per component and owned by the fork, on one rule: **lineage beats
namespace.** A tag prefix is a label; the number line is the component's
history, so every component continues the upstream line where one existed —
renaming the prefix changes nothing. The CLI continues `cli-v*` (last upstream
2.5.0 → fork starts 2.6.0); `source-v*` continues `envkeysource-v*` (2.4.3 →
2.4.4, and it must stay above the 2.4.3 trust anchor); `server-v*` continues
the community API line `apicommunity-v*` (2.3.6 → 2.4.0). Only `web-ui-v*`
starts at 1.0.0: it never shipped upstream. From the fork's first tag on, the
fork decides what is major, minor or patch. Wire compatibility is enforced by
the protocol and the parity gates, not by the number.

`source-v*` releases the fork's own `envk-source`, built from
`public/sdks/envkey-source`. It is a normal component now — fork semver, fork
signing key, release pipeline — with one retained exception: the installer still
accepts the **upstream** minisign key for version 2.4.3, the last upstream-built
artifact, because people already have those bytes installed. Everything else
must carry the fork key. The crypto corpus in that module is what makes a
rebuild safe to ship: `source-release.yml` runs `go test ./...` before anything
is built, so a wire-compatibility regression cannot be signed, let alone
published.

## The release flow

```bash
# code lands through a PR as usual — no version bump needed
gh pr merge --squash

# the tag is the release command
git checkout main && git pull
git tag cli-v2.5.1 && git push origin cli-v2.5.1
```

The workflow strips the prefix (`cli-v2.5.1` → `2.5.1`), stamps it into the
binary with `-ldflags -X`, builds, signs, and publishes. Desktop releases stamp
the tag into the Tauri config before building, so tagging is still the only
version step. Nothing publishes on merge to main.

## The gate: the artifact proves its version

A tag can never publish bytes that claim something else, because the check runs
the artifact rather than comparing text files:

- **CLI** — `scripts/release/build_cli_artifacts.sh` stamps
  `coreproc.CLIVersion` and runs every built binary; the linux leg of
  `cli-release.yml` re-runs the packaged artifact and fails unless
  `envk --version` prints the tag's version.
- **Server** — `main.version` is injected the same way; `server-release.yml`
  extracts the linux tarball and fails unless `envk-server --version` matches
  the tag.
- **Desktop** — Tauri needs the version before bundling, so the workflow writes
  the tag into `tauri.conf.json` (and `Cargo.toml`/`Cargo.lock`) before building;
  no committed bump is required. A `preflight` job resolves the version from the
  tag (`desktop-v*`) or the `workflow_dispatch` `version` input and fails before
  the build matrix starts. The publish job also checks the built bundles and
  updater feed carry that version.
- **Source** — `version.Version` is stamped the same way and `build_source.sh`
  runs the built binary before signing; the crypto corpus runs before the build.

## Resolving "latest" before any binary runs

Some readers act before a binary exists to ask, so they cannot call
`--version`. They resolve the newest `<component>-v*` release from the GitHub
releases list — the release list is the pointer, so publishing a release is the
only write and nothing has to be regenerated, committed or pushed afterwards:

| Reader | How it resolves latest |
| --- | --- |
| `https://env-k.dev/<artifact>/install.sh` | queries the releases API for the newest matching tag prefix; `ENVKEY_CLI_VERSION` / `ENVK_SERVER_VERSION` / `ENVK_SOURCE_VERSION` still pin explicitly, and `*_VERSION_URL` points the lookup at a mirror for hermetic tests |
| desktop (`include_str!` of `releases/cli/cli-version.txt` in `cli_install.rs`) | `desktop-release.yml` rewrites that file from the releases list before bundling; the committed copy is a dev fallback only — a desktop release requires a published CLI release |

The lookup is unauthenticated, which adds no risk: the minisign check on the
downloaded artifact is what establishes trust, and a wrong answer yields a 404
or a rejected signature, never an unverified install. (`stack-constants.ts`
still names version files for upstream's infra tooling; nothing in the fork
reads them.)

`docs-site/public/source/install.sh` keeps its pinned version inline on purpose
— that pin is a trust anchor (only the pinned version may be signed by the
upstream key), not a "latest" pointer.

## Adding a component

1. Add a `var version` (Go) or config field, defaulting to `dev`.
2. Stamp it in the build script with `-ldflags -X` from the tag.
3. Add the tag-vs-binary check to the release workflow.
4. If anything must know the version before the binary runs, resolve it from
   the releases list by tag prefix — do not add a hand-edited constant or a
   pointer file the release has to push back to main.
