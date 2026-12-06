# Design

## Context

`migrate-desktop-to-tauri` froze the TS CLI at 2.5.0 and ships it as a pkg-built sidecar. This port replaces that artifact with a Go build. What already exists in Go (module `public/sdks/envkey-source`, 7k lines): NaCl crypto (`box`/`secretbox`/`sign` via `golang.org/x/crypto`), trust structures (`SigningKey`, `EncryptionKey`, `EncryptedPrivkey`), fetch/ws/daemon plumbing, cobra CLI skeleton. What does not: the write path (encrypting configs, rolling keys, recovery flows), the 39 command groups (17.5k TS lines), and the core process (local HTTP server the desktop UI consumes, built on the 26k-line TS `core` lib). The TS `core` lib stays: the browser UI still runs it.

## Goals / Non-Goals

**Goals:**
- Full command + core-process parity with TS CLI 2.5.0, proven by differential testing, not by eye.
- Drop-in swap: existing registrations, keyring entries, config files keep working.
- Static binaries (CGO off) for win/mac-x64/mac-arm64/linux, fork-signed; Node runtime gone from the fork.
- Feature freeze: the port ships parity, no new features.

**Non-Goals:**
- Porting the browser UI's crypto (TS `core` stays).
- API server changes; wire format is frozen.
- New CLI features or flag changes during the port.

## Decisions

1. **Module layout.** New module `public/app/client/cli-go` importing envkey-source's packages directly (legal: non-main packages of a main module are importable). Write-path crypto is added to envkey-source's `crypto`/`trust` packages in place — additive, so envkey-source itself is unaffected and both binaries share one protocol implementation.
2. **Parity oracle.** The TS CLI stays in-repo and buildable. `scripts/parity/` generates golden fixtures (key bundles, encrypted configs, signed payloads, command stdout/exit-code captures) from the TS CLI against a local community API (`public/app/tests` harness + `start_dbs`), and replays every fixture against the Go binary in CI. Parity gate blocks merge per command cluster.
3. **Command framework.** cobra (already in the repo via envkey-source), one package per command group mirroring `cli/src/commands/` names so the parity harness can diff group-by-group. `--json`/auto-mode parity is part of the fixture set.
4. **Core process.** gorilla/mux HTTP server replicating the TS core process surface; route inventory extracted first from `public/app/core/src` client call sites (task 1.1) since it is undocumented. UA auth string `EnvKey-Client|envk|<token>` unchanged (`CORE_PROC_AGENT_NAME`, verified in the desktop migration — earlier drafts of this design said `EnvKeyCoreProc`, which is wrong); keyring via `zalando/go-keyring` (Keychain / wincred / D-Bus secret-service — same backends as `keytar`), entry names copied verbatim from TS `key_store`.
5. **Binary identity.** Ship `envk` as the binary name (fork identity); installers keep an `envkey` symlink for one release cycle for muscle-memory and script continuity.
6. **Packaging.** `CGO_ENABLED=0` cross-compile in one CI job; artifacts `envk_<ver>_<os>_<arch>.tar.gz` + `.minisig` (fork keypair from `migrate-desktop-to-tauri` task 5.5). `src-tauri` sidecars switch from upstream 2.5.0 tarballs to these builds; `fetch_sidecars.sh` becomes a local build step.
7. **Cutover.** install.sh serves Go artifacts (mandatory signature check per the fail-closed rule); TS CLI build removed from CI but source retained as oracle; README updated.

## Risks / Trade-offs

- **Write-path subtleties** (rolling keys, recovery, trust chain) are the highest-risk port: mitigated by golden-fixture tests generated from the TS implementation before any Go write-path code lands.
- **Core process HTTP surface is undocumented**: the route inventory (task 1.1) may reveal TS quirks the UI depends on; the inventory doc is a reviewable artifact before implementation.
- **Keyring entry compatibility**: a mismatch forces re-login on swap; the drop-in scenario in the spec is an explicit release gate.
- **CGO off** rules out libsodium bindings — fine, `x/crypto/nacl` is pure Go and already what envkey-source ships.
- **Duration**: this is months, not weeks; clusters ship incrementally behind the parity gate, so partial progress is always mergeable.

## Open Questions

- None blocking; cluster order (auth-first vs envs-first) is decided at task 1.2 completion based on fixture-harness ergonomics.
