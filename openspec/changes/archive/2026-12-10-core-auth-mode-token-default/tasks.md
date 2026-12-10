# Tasks

## 1. Implementation

- [x] 1.1 Default the server config and CLI resolution to `token`; keep `ua` explicit
- [x] 1.2 Accept the local CLI/desktop UA token in token mode (skip the origin guard; browsers cannot set UA)
- [x] 1.3 Make `StopCore` authenticate with the CLI UA credential
- [x] 1.4 Spawn the desktop core with `core start --auth-mode ua`
- [x] 1.5 Pin the resolved mode in `core install-service` units (now `token` by default)
- [x] 1.6 Update CLI README, core-process API, architecture, web-hosting and docker docs; drop vendor names from install docs

## 2. Verification

- [x] 2.1 Unit tests: default mode is token, UA accepted without Origin in token mode, `/stop` authenticated, precedence table, service units default to `--auth-mode token`
- [x] 2.2 Sandbox: default `core start` spawns `core serve --auth-mode token`, `/stop` is 403 unauthenticated, `envk accounts` works through the CLI UA token, `envk core stop` stops it; `--auth-mode ua` and `ENVK_CORE_AUTH_MODE=ua` keep `/stop` open; invalid value exits 1
- [x] 2.3 Full Go suite green under `-race`
