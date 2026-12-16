# release-versioning Specification

## Purpose

One version is typed by a human per release — the tag. Everything else is
derived from it, and the built artifact is the proof. This exists because four
hand-synced version strings drifted before, and nothing failed when they did.

## Requirements

### Requirement: Tag-per-component versioning
Each shippable component SHALL release on its own cadence with a prefixed tag
(`cli-v`, `server-v`, `desktop-v`, `source-v`) carrying a semantic version. No
unprefixed `v*` tags SHALL be used, since with several components in one
repository an unprefixed tag does not say what it releases.

#### Scenario: Release a component
- **WHEN** a `cli-v2.5.1` tag is pushed
- **THEN** the CLI release workflow builds, signs and publishes version 2.5.1 and nothing else is released

#### Scenario: Components release independently
- **WHEN** only the server changes
- **THEN** a `server-v*` tag releases the server without forcing a new CLI or desktop version

### Requirement: The artifact proves its version
A release workflow SHALL stamp the tag's version into the built artifact and
SHALL fail before publishing unless the artifact itself reports that version.
Comparing version strings across source files, installer defaults or pin files
SHALL NOT be the gate, since those can agree while the artifact disagrees.

#### Scenario: Stamped artifact
- **WHEN** a release artifact is built from a tag
- **THEN** running its `--version` prints exactly the tag's version, and a mismatch aborts the release

### Requirement: Latest-version resolution from the release list
Any consumer that must know the newest version before a binary can be executed
SHALL resolve it from the repository's release list by tag prefix — via the API
or through a pointer file regenerated from the release list and never
hand-edited — so publishing a release SHALL remain the only write that changes
what "latest" means. Explicit pins and mirror URLs SHALL still be accepted for
hermetic installs.

#### Scenario: Installer finds the newest release
- **WHEN** an installer runs with no version supplied
- **THEN** it resolves the newest release carrying its component's tag prefix and installs that version

#### Scenario: Pointer file preferred over the rate-limited API
- **WHEN** an installer resolves a version with no overrides
- **THEN** it reads the pointer file served from the product domain first and only calls the GitHub API (honoring `GITHUB_TOKEN` when present) if that fetch fails, because the unauthenticated API allows 60 requests per hour per IP while artifact downloads are not rate limited

#### Scenario: Shared network exhausts the GitHub rate limit
- **WHEN** the unauthenticated API quota for the caller's IP is spent and the pointer file is unreachable
- **THEN** the installer still installs the version stamped when it was deployed, warning on stderr, rather than failing

#### Scenario: Pointer file is stale
- **WHEN** a release has been published but the pointer file has not yet been regenerated
- **THEN** the installer installs the pointer's version, which is a published, signature-verified release, and the next regeneration (release event or hourly schedule) corrects it

#### Scenario: Nothing published yet
- **WHEN** no release matching the component's tag prefix exists and no explicit version was supplied
- **THEN** the installer fails with an actionable message rather than installing an arbitrary version

#### Scenario: Desktop bundles a published CLI
- **WHEN** a desktop release builds and no `cli-v*` release exists
- **THEN** the build fails rather than bundling against a stale committed version file

### Requirement: Installers served from the product domain
Each component SHALL expose a curl-able installer at
`https://env-k.dev/<artifact>/install.sh` that verifies every download against
the project's minisign key before extracting, and SHALL resolve its default
version from the release list while still accepting an explicit override.

#### Scenario: Documented one-liner installs the current release
- **WHEN** an operator runs the documented curl one-liner with no environment set
- **THEN** the installer resolves the current version, downloads it, verifies the signature and installs it

#### Scenario: Signature verification cannot run
- **WHEN** the verifier is unavailable on the target machine
- **THEN** the installer aborts rather than installing an unverified artifact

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
