# Spec Delta

## ADDED Requirements

### Requirement: Self-update version resolution

The `envk` and `envk-source` upgrade commands SHALL resolve the component's
latest version from its `env-k.dev` pointer file before consulting the GitHub
release list, SHALL honor an explicit version-URL override ahead of the pointer,
and SHALL treat a failed pointer read as a reason to fall back rather than an
error.

#### Scenario: Upgrade does not call the GitHub API

- **WHEN** `envk upgrade` or `envk-source upgrade` runs with no version override
  and the component's pointer file is reachable
- **THEN** the latest version comes from that pointer file and no request is
  made to `api.github.com`

#### Scenario: Pointer file is unavailable

- **WHEN** the pointer file cannot be read or contains an invalid version
- **THEN** the upgrade falls back to the GitHub release list

#### Scenario: Explicit version URL is invalid

- **WHEN** `ENVKEY_CLI_VERSION_URL` or `ENVK_SOURCE_VERSION_URL` is set and
  returns an invalid version
- **THEN** the upgrade fails with an actionable error instead of falling back

### Requirement: Newest version is the highest matching version

Release-list consumers SHALL select the highest semantic version among tags
carrying the component prefix, regardless of the order the API returns them in.

#### Scenario: Release list is out of order

- **WHEN** the release list returns `cli-v2.9.9` before `cli-v2.9.11`
- **THEN** self-update, pointer-file stamping, installer fallback, Docker image
  resolution, desktop bundling, and sidecar builds all resolve `2.9.11`

#### Scenario: No matching tag

- **WHEN** no tag carries the component prefix
- **THEN** the consumer fails or keeps its documented fallback rather than
  selecting an unrelated tag
