# Core allowed-origins flag

## Why

Token mode is now the default and browser access needs an allowlisted
`Origin`, but the only way to set it was the `ENVK_CORE_ALLOWED_ORIGINS`
environment variable. Starting a Web UI pairing then required exporting a
variable (and remembering to keep it for every restart). A flag on the
commands that start the core makes the first run a single line, and
scheme-less values keep it short.

## What Changes

- `core start`, `core restart` and `core serve` accept `--allowed-origins`,
  a comma-separated list of browser origins.
- Values are normalized: lowercase, no trailing slash, paths dropped, and a
  missing scheme defaults to https (`localhost:5173` becomes
  `https://localhost:5173`; pass `http://...` for an http dev server).
- `null`, non-http(s) schemes and malformed values fail before anything
  starts. When the flag is absent, `ENVK_CORE_ALLOWED_ORIGINS` still applies;
  the environment parser keeps its fail-closed behavior (bad entries are
  dropped).
- `core start`/`restart` pass the normalized list to the spawned `core serve`.

## Impact

- `internal/cmd/core.go` (+ tests), `internal/coreproc/server/browser.go`
  (shared normalizer, exported for the flag), CLI README, core-process API,
  web-hosting/docker/server docs.
- No wire or state change.
