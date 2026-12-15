# Spec Delta

## ADDED Requirements

### Requirement: Core process token host routing

The Go core process SHALL route invite and device-grant load, accept, and external-auth requests to the API host encoded in the third underscore-separated token segment, regardless of whether the token starts with `i_` or `dg_`. It SHALL fail malformed tokens without making an API request.

#### Scenario: Device grant uses embedded host

- **WHEN** the core loads or accepts a `dg_` token whose base58 host segment decodes to `envkey.example.com`
- **THEN** it posts the API request to `https://envkey.example.com/action` and persists that host for the accepted device

#### Scenario: Invite uses embedded host

- **WHEN** the core loads or accepts an `i_` token whose base58 host segment decodes to `envkey.example.com`
- **THEN** it posts the API request to `https://envkey.example.com/action`

#### Scenario: Device grant external auth uses embedded host

- **WHEN** a device-grant token requires external authentication and the core starts or polls the external-auth flow
- **THEN** it uses the host decoded from that token rather than the default cloud host

#### Scenario: Malformed token makes no API request

- **WHEN** the token lacks a decodable third segment
- **THEN** the core returns a validation failure without contacting any API host

### Requirement: CLI-key authenticated actions

The Go core process SHALL authenticate API actions for CLI-key accounts with `cliAuthParams` signed over `[userId, orgId]` using the CLI-key account's stored private key. It SHALL store and use the account's bare API host for subsequent requests, including self-hosted hosts.

#### Scenario: Follow-up API action uses CLI-key auth

- **WHEN** a CLI key is authenticated and a subsequent API-backed action is dispatched with the raw CLI key as the account context
- **THEN** the request carries `cliAuthParams` for that CLI user and succeeds instead of failing authentication

#### Scenario: Self-hosted CLI-key host is preserved

- **WHEN** a CLI key embeds `-selfhosted.example.com`
- **THEN** the stored `hostUrl` is `selfhosted.example.com` and follow-up API requests are posted to `https://selfhosted.example.com/action`

#### Scenario: Cloud CLI-key default host

- **WHEN** a CLI key has no host suffix
- **THEN** the stored `hostUrl` is the bare default API host and follow-up requests use its HTTPS origin
