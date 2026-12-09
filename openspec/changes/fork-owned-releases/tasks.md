# Tasks

The code landed ahead of this change record (`548ac56..a491a07`); sections 1–3
are the implemented work with its proof, section 4 is what remains operational
before the first tag can go out.

## 1. Naming and installers (shipped)

- [x] 1.1 Distribution artifacts renamed to `envk-server_*` / `envk-source_*`; `envkey` / `envkey-source` installed as compatibility aliases (never clobber a real file at the alias path, skip a name already resolving on PATH) — `src-tauri/src/cli_install.rs`, `docs-site/public/*/install.sh`
- [x] 1.2 Installers served from the product domain (`https://env-k.dev/<artifact>/install.sh`), default version resolved from the release list, `ENVK_*_VERSION` still pins, minisign verification before extraction, fail closed when minisign is missing — docs_check.sh installer checks green

## 2. Version unification (shipped)

- [x] 2.1 Tag-per-component (`cli-v*`, `server-v*`, `desktop-v*`, `source-v*`); each binary stamped via `-ldflags -X` and the release workflow runs the artifact's `--version` before publishing — cli-release.yml, server-release.yml, source-release.yml
- [x] 2.2 No hand-synced version strings and no pointer push: installers and the desktop build resolve "latest" from the release list by tag prefix (`desktop-release.yml` refreshes `releases/cli/cli-version.txt` before bundling) — dropin_gate.sh exercises the installer through the resolution path via the mirror URL override (GATE PASS, linux/amd64)

## 3. Source rebuild (shipped)

- [x] 3.1 `scripts/release/build_source.sh`: five CGO-free targets, version stamp checked against the tag before signing, fork-key minisign on every artifact — built + verified locally (signature verifies against `minisign-fork.pub`)
- [x] 3.2 `source-release.yml`: crypto corpus (`go test ./...`) runs before any build; publish job refuses incomplete or unsigned asset sets — workflow parses, cli-producer guard green
- [x] 3.3 `scripts/release/build_source_sidecar.sh` stages the desktop sidecar per triple; desktop-release.yml builds both sidecars; sha256 pins, `ENVKEY_ARTIFACTS_DIR` mirror requirement and `continue-on-error` tolerance removed — live `/fetch` round-trip against the parity stack decrypted a fork-built fetch (`export 'SPIKE_SECRET'='live-fetch-proof'`)
- [x] 3.4 Upstream-key exception kept for the pinned 2.4.3 bytes only — `docs-site/public/source/install.sh` trust policy

## 4. Operational gates (open — first release blocked on these)

- [x] 4.1 Create the `MINISIGN_SECRET_KEY` repository secret (fork key matching `minisign-fork.pub`) so source-release.yml and cli-release.yml can sign in CI — set 2026-12-09
- [x] 4.2 Push the first tags (`cli-v2.6.0`, `server-v2.4.0`, `source-v2.4.4`, `web-ui-v1.0.0` pushed 2026-12-09; all four resolve from the release list, verify against their public keys, and report the tag version — `desktop-v3.0.0` awaits its own release decision)
