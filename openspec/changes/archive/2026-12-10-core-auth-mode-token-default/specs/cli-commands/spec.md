# Spec Delta

## MODIFIED Requirements

### Requirement: Core auth mode selection
The CLI SHALL let `core start`, `core restart`, `core serve` and
`core install-service` select the core process auth mode with
`--auth-mode ua|token`. The flag SHALL override `ENVK_CORE_AUTH_MODE`, which
SHALL override the default `token`. The desktop shell SHALL start the core with
`ua` explicitly. An unknown mode SHALL exit non-zero with an explicit error.
Commands that spawn or install a core SHALL pass the resolved mode to it, and
an installed service SHALL keep the mode across restarts without relying on
the caller's environment.

#### Scenario: Flag wins over the environment
- **WHEN** `core start --auth-mode ua` runs with `ENVK_CORE_AUTH_MODE=token`
- **THEN** the spawned `core serve` runs in ua mode

#### Scenario: Environment fallback
- **WHEN** `core serve` runs with `ENVK_CORE_AUTH_MODE=ua` and no flag
- **THEN** the core serves in ua mode

#### Scenario: Default mode
- **WHEN** neither the flag nor the variable is set
- **THEN** the core runs in `token` mode

#### Scenario: Desktop requests the legacy contract
- **WHEN** the desktop shell starts the core
- **THEN** it passes `--auth-mode ua` and the UI keeps using its
  EnvKey-Client User-Agent

#### Scenario: Installed service persists the mode
- **WHEN** `core install-service` runs without a mode setting
- **THEN** the systemd unit or launchd plist starts `core serve` with
  `--auth-mode token`

#### Scenario: Invalid mode
- **WHEN** `--auth-mode` or `ENVK_CORE_AUTH_MODE` holds a value other than
  `ua` or `token`
- **THEN** the command exits non-zero with an explicit error and starts
  nothing
