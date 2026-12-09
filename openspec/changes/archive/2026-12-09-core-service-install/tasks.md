# Tasks

## 1. Implementation

- [x] 1.1 Add `core install-service` / `uninstall-service` with pure, testable unit/plist generation and install/uninstall command runners (`internal/cmd/core_service.go`)
- [x] 1.2 Generate the systemd user unit and launchd LaunchAgent, create the log directory, stop a running core before starting the service, and print the Linux lingering hint
- [x] 1.3 Make uninstall idempotent and fail explicitly on unsupported platforms
- [x] 1.4 Document the commands in the CLI README

## 2. Verification

- [x] 2.1 Unit tests: Linux unit content/quoting, macOS plist escaping, unsupported OS, install/uninstall file and command sequence, log-path extraction, idempotent uninstall
- [x] 2.2 Ubuntu 24.04 VM (multipass): install → unit active and `/alive`; reboot with lingering → active 5 s after boot without login and `/alive`; uninstall → unit gone, ports closed, second uninstall succeeds
- [x] 2.3 Full Go suite green under `-race`
