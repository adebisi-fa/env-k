# Tasks

## 1. Implementation

- [x] 1.1 Resolve the mode as flag > `ENVK_CORE_AUTH_MODE` > `ua`, validating `ua`/`token`
- [x] 1.2 Add `--auth-mode` to `core start`, `core restart`, `core serve`, `core install-service`
- [x] 1.3 Pass the resolved mode to spawned `core serve` children and auto-started cores
- [x] 1.4 Pin the mode in the systemd unit and launchd plist
- [x] 1.5 Update CLI README, core process API doc, web-hosting and docker docs

## 2. Verification

- [x] 2.1 Unit tests: precedence/validation table, unit/plist content with the explicit mode, default `ua`
- [x] 2.2 Sandbox run: token mode gives 403 without Origin and 200 with bearer + Origin; spawned argv contains `--auth-mode token`; env fallback works; `ua` keeps `/stop` open; invalid value exits 1
- [x] 2.3 Full Go suite green under `-race`
