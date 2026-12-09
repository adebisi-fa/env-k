# Core service installation

## Why

Task 3.6 of the archived `port-cli-to-go` change was the only deferred CLI
feature: without the desktop shell, nothing starts the core process at boot.
This change implements `envk core install-service` / `uninstall-service` and
proves boot start on a clean Ubuntu VM.

## What Changes

- `envk core install-service` installs a per-user service that runs
  `envk core serve` at boot/login:
  - Linux: `~/.config/systemd/user/envk-core.service` (systemd user unit),
    `systemctl --user daemon-reload` + `enable --now`.
  - macOS: `~/Library/LaunchAgents/dev.envk.core.plist` (launchd LaunchAgent),
    `launchctl load -w`.
- `envk core uninstall-service` disables/removes the service (idempotent).
- Installing stops a core started by `core start` or the desktop shell so the
  service owns the ports; stdout/stderr go to `~/.envkey/logs/core.log`.
- Linux boot start without a login additionally needs lingering
  (`loginctl enable-linger <user>`); the command prints the hint and does not
  take privilege.
- Unsupported platforms fail with an explicit error.

## Impact

- New commands in `internal/cmd/core_service.go` (+ tests), README core-process
  section.
- No wire/protocol or state-format change; the service runs the existing
  `core serve`.
- Verified on Ubuntu 24.04 (multipass): unit active and `/alive` after
  install, active 5 s after reboot with no login, uninstall removes the unit
  and closes the ports, second uninstall succeeds.
