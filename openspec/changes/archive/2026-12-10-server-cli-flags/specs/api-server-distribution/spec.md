# Spec Delta

## ADDED Requirements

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
