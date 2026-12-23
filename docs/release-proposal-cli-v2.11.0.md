# Release Proposal — `cli-v2.11.0`

**Status:** ready for approval  
**Date:** 2026-12-23  
**Baseline:** `cli-v2.10.2`  
**Type:** minor  
**Reason:** new core behavior since 2.10.2, completed parity tests, and the
two CLI shape/verbosity gaps closed.

## Summary

Ship the completed Go core parity work. This is a CLI/core release only; no
server, desktop, source, or web-UI changes.

## Scope

**Core parity**

- Revocation-request processing and post-success trust/re-encryption.
- Outdated-graph commit rebuild and conflict gate.
- Fetch clearing for deleted or revoked environment parts.
- Block environment loading after connect.
- Empty locals and inheritance composite handling.
- v1 upgrade status and invite tokens.

**CLI correctness**

- Parser/validation JSON now uses yargs' `{"ok":false,"message":…}`; command
  failures keep `{"ok":false,"error":…}`.
- `--verbose` now emits project-detection diagnostics and `apps current`
  failure context.

**Engineering**

- 14-scenario TS↔Go core-contract gate.
- Manual core-contract CI.
- macOS/Windows platform-runtime workflow.
- Six core test-oracle debts and both CLI test-oracle debts closed.

## Evidence

| Gate | Status |
|---|---|
| `go test ./...` | PASS, after the final CLI fixes |
| Windows/Darwin cross-compile | PASS, after the final CLI fixes |
| Core-contract Tier 1 | PASS, 14/14 |
| CLI corpus, 58 cases | Release workflow gate |
| Linux drop-in | PASS; rerun in pre-tag gates |
| Windows Go runtime | PASS; rerun in pre-tag gates |
| macOS Go runtime | BLOCKED — hosted runner capacity |
| Full drop-in macOS/Windows | NOT RUN — needs API stack |
| `MINISIGN_SECRET_KEY` | Required; workflow fails closed |

No documented CLI partials remain.

## Known limitations

- macOS runtime was not executed; artifacts are cross-compiled and statically
  verified.
- Full TS→Go drop-in is proven on Linux only.
- Revocation-request creation remains disabled upstream.
- `DEPLOY_SELF_HOSTED` remains intentionally unported;
  `SIGN_IN_PENDING_SELF_HOSTED` stays a 501.
- `core install-service` / `uninstall-service` are login-scoped by design:
  systemd user unit on Linux, LaunchAgent on macOS. Linux boot-without-login
  needs optional manual `loginctl enable-linger`; Windows has no service
  command.

## Artifacts

Signed, `CGO_ENABLED=0`:

- `envk_2.11.0_linux_amd64.tar.gz`
- `envk_2.11.0_windows_amd64.tar.gz`
- `envk_2.11.0_darwin_amd64.tar.gz`
- `envk_2.11.0_darwin_arm64.tar.gz`

Each with `.minisig`. The Linux artifact must print `2.11.0` from
`envk --version`.

## Release steps

1. Freeze `main`; confirm only the pre-existing UI edit is uncommitted.
2. Re-run the pre-tag gates:
   - CLI `go test ./...`
   - core-contract `--tier=1`
   - Windows platform-runtime job
   - Linux drop-in gate
3. Add `releases/cli/cli/release_notes/2.11.0.md`.
4. Refresh stale version references in `docs/cli-migration.md` (currently 2.8.3).
5. Tag and push:

```bash
git tag cli-v2.11.0
git push origin cli-v2.11.0
```

6. Workflow builds four signed targets, runs the 58-case parity corpus, and
   publishes only if every leg passes.
7. Verify assets and run the installer smoke on Linux and Windows.
8. Run macOS runtime when a runner is available; do not block the tag on GitHub
   capacity.

## Decision requested

- **Approve `cli-v2.11.0` now** — recommended. Code and tests are complete;
  macOS runtime is externally blocked and was not a prior release gate.
- **Hold** — only if the full macOS/Windows drop-in gate is binding for this
  release. That needs a self-hosted/cloud Mac and an API stack.
