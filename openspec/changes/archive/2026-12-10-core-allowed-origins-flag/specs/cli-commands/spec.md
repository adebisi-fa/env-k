# Spec Delta

## ADDED Requirements

### Requirement: Core allowed-origins flag
The CLI SHALL let `core start`, `core restart` and `core serve` set the
token-mode browser origin allowlist with `--allowed-origins`, a comma-separated
list. A value without a scheme SHALL default to `https`, values SHALL be
lowercased and reduced to their origin (no trailing slash or path), and
`null`, non-http(s) schemes, or otherwise malformed values SHALL exit non-zero
before starting anything. When the flag is absent, `ENVK_CORE_ALLOWED_ORIGINS`
SHALL remain in effect. Commands that spawn a core SHALL pass the normalized
list to it.

#### Scenario: Scheme defaults to https
- **WHEN** `core start --allowed-origins localhost:5173` runs
- **THEN** the core allows `https://localhost:5173`

#### Scenario: Explicit http origin
- **WHEN** `core start --allowed-origins http://localhost:5173` runs
- **THEN** the core allows `http://localhost:5173` and not the https form

#### Scenario: Environment fallback
- **WHEN** no `--allowed-origins` flag is given
- **THEN** `ENVK_CORE_ALLOWED_ORIGINS` provides the allowlist

#### Scenario: Invalid origin
- **WHEN** the flag holds `null`, a non-http(s) scheme, or a malformed value
- **THEN** the command exits non-zero with an explicit error and starts
  nothing

#### Scenario: Spawn propagation
- **WHEN** `core start` or `core restart` spawns `core serve`
- **THEN** the child argv carries the normalized `--allowed-origins` list
