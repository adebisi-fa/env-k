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
