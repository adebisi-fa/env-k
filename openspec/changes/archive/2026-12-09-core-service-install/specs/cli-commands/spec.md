# Spec Delta

## ADDED Requirements

### Requirement: Core service installation
The CLI SHALL provide `core install-service` and `core uninstall-service` to
run the core process as a per-user service independent of the desktop shell:
a systemd user unit on Linux and a launchd LaunchAgent on macOS. The service
SHALL run `core serve`, write logs under `~/.envkey/logs/`, and installing
SHALL stop an already-running core so the service owns the ports.
Unsupported platforms SHALL fail with an explicit error.

#### Scenario: Linux install and boot start
- **WHEN** `core install-service` runs on Linux with lingering enabled
- **THEN** the systemd user unit is enabled and starts `core serve` at boot,
  and `/alive` responds without a login

#### Scenario: Uninstall
- **WHEN** `core uninstall-service` runs
- **THEN** the service is stopped and removed, the ports close, and a second
  uninstall still succeeds

#### Scenario: Unsupported platform
- **WHEN** `core install-service` runs on a platform without a supported
  service manager
- **THEN** it exits non-zero with an explicit error and writes nothing
