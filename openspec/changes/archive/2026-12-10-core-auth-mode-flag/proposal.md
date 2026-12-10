# Core auth mode flag

## Why

The core auth mode (`ua` default, `token` for browser access) was selectable
only through `ENVK_CORE_AUTH_MODE`. Operators starting or installing the core
from the CLI had to keep the variable in their environment, and a service
installed by `core install-service` did not record the mode at all, so it
always came back as `ua`. A first-class flag makes the choice explicit and
lets the service persist it.

## What Changes

- `core start`, `core restart`, `core serve` and `core install-service` accept
  `--auth-mode ua|token`.
- Precedence: `--auth-mode` flag > `ENVK_CORE_AUTH_MODE` > `ua`; an unknown
  value exits non-zero with an explicit error.
- `core start`/`core restart` pass the resolved mode to the detached
  `core serve` child; auto-started cores (read commands) resolve the env var.
- `core install-service` pins the resolved mode in the systemd unit
  `ExecStart` and the launchd `ProgramArguments`, so the service keeps the
  mode without an environment variable.

## Impact

- `internal/cmd/core.go`, `internal/cmd/core_service.go` (+ tests),
  `internal/cmd/session.go`, CLI README, `docs/core-process-api.md`, and the
  web-hosting/docker install docs.
- No wire/state change: the server config field and token already exist.
