# Token auth mode by default

## Why

Token mode is the browser seam and the Web UI is the encouraged management
surface, but the core still defaulted to `ua` (the desktop/2.5.0 User-Agent
contract). Operators had to opt in on every start and remember to persist the
mode in a service. Flip the default to `token` and let the desktop shell ask
for `ua` explicitly, which is the only consumer that needs it.

## What Changes

- The core process defaults to `token` when no flag or
  `ENVK_CORE_AUTH_MODE` is supplied; `ua` remains available and unchanged.
- The CLI resolves flag > `ENVK_CORE_AUTH_MODE` > `token`; `core start`,
  `restart`, `serve` and `install-service` follow the new default.
- The desktop shell spawns `core start --auth-mode ua`, because its UI
  authenticates with the window's EnvKey-Client User-Agent.
- Token mode also accepts the local CLI/desktop UA token on authenticated
  routes. Browsers cannot set `User-Agent`, so this keeps `envk` commands and
  `core stop` working without an `Origin` while browser requests keep the
  allowlist, Host, CORS/PNA and rate-limit guards.
- Docs and specs updated; Web UI hosting no longer tells operators to pass
  `--auth-mode token` explicitly.

## Impact

- `internal/coreproc/server` (default + token-mode UA credential),
  `internal/coreproc/lifecycle.go` (`StopCore` sends the CLI credential),
  `internal/cmd` (default resolution and service units), `src-tauri` (desktop
  spawn args), CLI README, core-process API, architecture, install docs.
- No wire or state-format change. Existing `ua` deployments keep working by
  setting the flag or the variable (installed services already pin the mode).
