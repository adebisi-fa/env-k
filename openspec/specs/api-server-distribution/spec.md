# api-server-distribution Specification

## Purpose
Defines how the API server is built and run: a single self-contained static binary per platform with no Node runtime, configured by the existing environment variables, operating on the existing MySQL schema.

## Requirements

### Requirement: Single static binary
The API server SHALL be distributed as a single self-contained static binary with no Node.js or other runtime dependency.

#### Scenario: Run on a clean host
- **WHEN** the binary is copied to a host with no Node.js installed
- **THEN** the server starts and serves requests with no runtime install

### Requirement: Cross-platform signed builds
Release CI SHALL build the server binary for Windows, macOS (x86_64 + aarch64), and Linux from one Go toolchain, each accompanied by a fork-key signature verifiable with the project's minisign public key.

#### Scenario: One toolchain, all platforms
- **WHEN** release CI builds the server
- **THEN** binaries for all target platforms are produced from a single Go toolchain and signed

### Requirement: Environment-variable configuration
The Go server SHALL be configured by the same environment variables the TS server reads (database connection, ports, domain, community auth hash, SMTP, feature flags), with the same required-versus-optional behavior.

#### Scenario: Same env contract
- **WHEN** the server starts with the TS server's environment
- **THEN** it binds the same ports and connects to the same database with no new required variables

### Requirement: Existing-schema operation
The Go server SHALL operate on the existing MySQL `objects` schema and data in place, running the same SQL migrations, with no data migration or schema rewrite.

#### Scenario: Adopt an existing database
- **WHEN** the Go server starts against a database created and populated by the TS server
- **THEN** it reads and writes the existing rows correctly and runs only the existing migrations

### Requirement: Release artifact naming
Server releases SHALL publish `envk-server_<version>_<os>_<arch>.tar.gz` with
the `envk-server` binary at the archive root, a detached `.minisig` made with
the server minisign key, and a `SHA256SUMS` covering the tarballs. The version
in the file name SHALL equal the version the binary reports.

#### Scenario: Install from a release
- **WHEN** an operator downloads a server release tarball and verifies its signature
- **THEN** extracting it yields `envk-server` at the archive root, ready to run

#### Scenario: Unsigned artifact is refused
- **WHEN** a tarball has no `.minisig` or its signature does not verify
- **THEN** the installer aborts before extracting anything

### Requirement: Tag-vs-binary version gate
The server release workflow SHALL derive the release version from the
`server-v<version>` tag, stamp it into the binary at build time, and refuse to
publish unless the built binary's `--version` output equals the tag's version.

#### Scenario: Tag disagrees with the build
- **WHEN** the built binary reports a version other than the tag's
- **THEN** the workflow fails and no artifact is published

#### Scenario: Manual dispatch without a tag
- **WHEN** the workflow runs from a manual dispatch rather than a tag
- **THEN** it builds with a non-release version label and publishes nothing

### Requirement: Container image publication
Release CI SHALL publish versioned images to GHCR alongside the signed release
artifacts: `envk-server` (also serving the web UI) for `server-v*` releases and
`envk-web` for `web-ui-v*` releases, each with a `latest` tag. Image builds
SHALL fetch and minisign-verify the signed release artifacts; the image path
SHALL NOT build unsigned source.

#### Scenario: Server release publishes an image
- **WHEN** a `server-v*` release is published
- **THEN** CI pushes `envk-server:<version>` and `envk-server:latest` after
  verifying the release artifacts inside the build

### Requirement: Compose defaults to published images
The bundled compose file SHALL deploy the published images by default, with a
documented local build fallback from the same verified artifacts.

#### Scenario: Compose defaults to the published image
- **WHEN** an operator runs the bundled compose file without overrides
- **THEN** it deploys the published `envk-server` image, not a local build

### Requirement: Configuration flags
The API server SHALL accept CLI flags for every environment setting. An
explicitly set flag SHALL override the environment, and unset flag fields SHALL
inherit it. The one-line JSON environment forms SHALL remain; the CLI SHALL
expose their fields flattened. `migrate` SHALL accept the database flags.

#### Scenario: Flag overrides the environment
- **WHEN** the server starts with `DATABASE_HOST` set and `-database-host` also set
- **THEN** the flag value is used

#### Scenario: Env JSON fields are inherited
- **WHEN** `SMTP_TRANSPORT_JSON` sets host, user, and password, and only
  `-smtp-port` is passed
- **THEN** the port changes and the JSON host/user/password still apply

#### Scenario: Flat CLI for JSON settings
- **WHEN** no SMTP JSON is present and `-smtp-host`, `-smtp-user`,
  `-smtp-pass`, and `-sender-email` are passed
- **THEN** the server configures SMTP from those flags, with port 587 and
  certificate verification as defaults

#### Scenario: Migrate accepts database flags
- **WHEN** `envk-server migrate -database-uri mysql://…` runs
- **THEN** the migration connects using the flag value

#### Scenario: Env-only deployments are unchanged
- **WHEN** the server starts with only the documented environment variables
- **THEN** it behaves as before, with no flags required

### Requirement: Web UI asset serving and cache

The Go server SHALL serve the hosted `/ui/` web UI without returning `index.html` for missing asset paths. It SHALL set revalidation caching for the unhashed `index.js` entrypoint so browsers fetch updated bundles after deployment, while content-hashed assets may cache long term.

#### Scenario: Missing source map returns 404

- **WHEN** a client requests `/ui/index.js.map` and no such file exists in the UI bundle
- **THEN** the server responds 404 and does not return `index.html`

#### Scenario: Missing script asset returns 404

- **WHEN** a client requests a missing `/ui/*.js` file
- **THEN** the server responds 404 instead of the SPA fallback

#### Scenario: Unhashed index.js revalidates

- **WHEN** the server returns `/ui/index.js`
- **THEN** its `Cache-Control` header requires revalidation rather than a one-week fresh cache

#### Scenario: Application route still loads

- **WHEN** a client requests the UI root or an extensionless application path under `/ui/`
- **THEN** the server serves `index.html` with no-cache semantics as before
