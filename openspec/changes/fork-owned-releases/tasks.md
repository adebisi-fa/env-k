# Tasks

The code landed ahead of this change record (`548ac56..a491a07`); sections 1–3
are the implemented work with its proof, section 4 is what remains operational
before the first tag can go out.

## 1. Naming and installers (shipped)

- [x] 1.1 Distribution artifacts renamed to `envk-server_*` / `envk-source_*`; `envkey` / `envkey-source` installed as compatibility aliases (never clobber a real file at the alias path, skip a name already resolving on PATH) — `src-tauri/src/cli_install.rs`, `docs-site/public/*/install.sh`
- [x] 1.2 Installers served from the product domain (`https://env-k.dev/<artifact>/install.sh`), default version resolved from the published pointer, `ENVK_*_VERSION` still pins, minisign verification before extraction, fail closed when minisign is missing — docs_check.sh installer checks green

## 2. Version unification (shipped)

- [x] 2.1 Tag-per-component (`cli-v*`, `server-v*`, `desktop-v*`, `source-v*`); each binary stamped via `-ldflags -X` and the release workflow runs the artifact's `--version` before publishing — cli-release.yml, server-release.yml, source-release.yml
- [x] 2.2 Generated pointers: publish jobs write `docs-site/public/{cli,server,source}-version.txt` and push to main; the four hand-synced strings are gone — dropin_gate.sh exercises the installer through the pointer path (GATE PASS, linux/amd64)

## 3. Source rebuild (shipped)

- [x] 3.1 `scripts/release/build_source.sh`: five CGO-free targets, version stamp checked against the tag before signing, fork-key minisign on every artifact — built + verified locally (signature verifies against `minisign-fork.pub`)
- [x] 3.2 `source-release.yml`: crypto corpus (`go test ./...`) runs before any build; publish job refuses incomplete or unsigned asset sets; pointer push after publish — workflow parses, cli-producer guard green
- [x] 3.3 `scripts/release/build_source_sidecar.sh` stages the desktop sidecar per triple; desktop-release.yml builds both sidecars; sha256 pins, `ENVKEY_ARTIFACTS_DIR` mirror requirement and `continue-on-error` tolerance removed — live `/fetch` round-trip against the parity stack decrypted a fork-built fetch (`export 'SPIKE_SECRET'='live-fetch-proof'`)
- [x] 3.4 Upstream-key exception kept for the pinned 2.4.3 bytes only — `docs-site/public/source/install.sh` trust policy

## 4. Operational gates (open — first release blocked on these)

- [ ] 4.1 Create the `MINISIGN_SECRET_KEY` repository secret (fork key matching `minisign-fork.pub`) so source-release.yml and cli-release.yml can sign in CI
- [ ] 4.2 Grant the workflow bot write access to protected `main` for the pointer push step
- [ ] 4.3 Push the first tags (`cli-v*`, `server-v*`, `source-v*`) and confirm each publish job moves its pointer; until then the installers' pointer fetch has no published target and docs_check skips the curl one-liner with a printed reason
