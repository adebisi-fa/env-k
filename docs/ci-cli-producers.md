# CI CLI producers (change port-cli-to-go, task 6.1)

The Go CLI is the only CLI this repository builds for release. The TypeScript
CLI (`public/app/client/cli-ts`) stays as the frozen 2.5.0 parity oracle; it is
never a release artifact.

## Inventory — workflow → CLI build → artifact

| Workflow | Trigger | CLI build step | Artifact |
|---|---|---|---|
| `cli-release.yml` | push `cli-v*` tag; manual dispatch | `scripts/release/build_cli_artifacts.sh` cross-builds `public/app/client/cli` for windows/amd64, darwin/amd64, darwin/arm64, linux/amd64 (signed, verified) | `envk_<ver>_<os>_<arch>.tar.gz` + `.minisig`, uploaded and published as the `cli-v<ver>` GitHub Release |
| `desktop-release.yml` | push `desktop-v*` tag; manual dispatch | `scripts/release/build_sidecar.sh <triple>` builds the Go CLI as the Tauri `envk-cli` externalBin; `scripts/release/build_source_sidecar.sh <triple>` builds `envk-source` the same way | `envk-cli-<triple>` and `envk-source-<triple>` inside the desktop bundles; nothing is fetched from upstream |
| `cli-parity.yml` | PR/push on `scripts/parity/**`, `public/app/client/cli/**`, itself; dispatch / reusable call | none for release — the candidate binary is supplied by the caller; `replay.sh` builds the TS oracle with webpack whenever `build/envkey-cli.js` is missing (candidate runs included) and runs it for the self-check/setup cases | parity verdict only, no artifact. Default run is the TS oracle self-check |
| `ci-guard.yml` | PR/push on `.github/workflows/**` or `scripts/release/**`; dispatch | none — runs `scripts/release/check_cli_producers.sh` | guard verdict only |

No workflow contains a TS CLI packaging invocation (webpack, the TS CLI
package's npm build/pkg scripts, `pkg`, or an upstream `envkey-cli_<ver>`
tarball). Both release workflows build only Go.

## The oracle is not a producer

`scripts/parity/replay.sh` and `capture.sh` build
`public/app/client/cli-ts/build/envkey-cli.js` with webpack whenever it is missing,
including Go-candidate runs, and `replay.sh` runs it for the TS self-check and
`--setup-cases`. That is local harness behavior: it recreates the oracle, never
releases it. Keep it — the parity corpus would lose its reference otherwise.

## Guard

`scripts/release/check_cli_producers.sh` scans every workflow and fails (exit 1,
with `::error file=…,line=…` annotations) if one reintroduces a TS CLI release
path:

- `webpack.cli`, `envkey-cli.js`, `build-check`, the TS CLI `build/` output
  directory, or the TS CLI package path in an invocation position
  (`cd`/`pushd`/`--prefix`/`-C`/`working-directory:`/uploaded `path:`, with
  optional `./` and quotes);
- `pkg` packaging (`npx pkg`, `npm run|exec pkg`, `pkg … --targets`,
  `pkg-fetch`);
- an upstream `envkey-cli_<ver>` tarball reference;
- `fetch_sidecars.sh` without `--source-only` (that fetches the frozen TS CLI
  sidecar into the desktop bundle).

It runs on every workflow/release-script PR (`ci-guard.yml`) and as the first
step of `cli-release.yml`, so a tag push cannot bypass it. Run it locally with:

```bash
scripts/release/check_cli_producers.sh
```

CI execution status: the workflows are locally linted (`actionlint`) and their
CLI-producing steps are emulated locally. `cli-release.yml` has a successful
GitHub Actions run for [`cli-v2.8.3`](https://github.com/adebisi-fa/env-k/actions/runs/48859044899),
and the matching [`cli-v2.8.3` release](https://github.com/adebisi-fa/env-k/releases/tag/cli-v2.8.3)
contains the four signed target pairs. Future tag runs still require the
`MINISIGN_SECRET_KEY` repository secret.
