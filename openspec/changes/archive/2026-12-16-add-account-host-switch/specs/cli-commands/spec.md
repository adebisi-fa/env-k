# Spec Delta

## ADDED Requirements

### Requirement: Account API host switch command

The Go CLI SHALL provide `envk accounts set-host <host>` to repoint stored
organization accounts at a different API host, selecting one account with the
existing `--account`/`--org` rules or every account with `--all`, optionally
filtered by `--from <host>`. `--all` SHALL conflict with `--account`/`--org`, and
`--from` SHALL require `--all`. Human and `--json` output SHALL report each
account's old and new host.

#### Scenario: Single account migration

- **WHEN** a user runs `envk accounts set-host envk.example.com --account you@example.com`
- **THEN** that account's stored host becomes `envk.example.com` and the command reports the old and new host

#### Scenario: Bulk migration filtered by host

- **WHEN** a user runs `envk accounts set-host new.example.com --all --from old.example.com`
- **THEN** every stored account currently on `old.example.com` is updated and accounts on other hosts are left untouched

#### Scenario: Conflicting selectors

- **WHEN** `--all` is combined with `--account`, or `--from` is used without `--all`
- **THEN** the command exits non-zero without dispatching any change

### Requirement: API host normalization

The CLI and core SHALL store account hosts as bare `host[:port]` and accept an
optional `https://` prefix. Non-HTTPS schemes, paths, queries, fragments,
userinfo, and whitespace SHALL be rejected before any state is written.

#### Scenario: Invalid host rejected

- **WHEN** the host uses a non-HTTPS scheme or contains a path, query, fragment, userinfo, or whitespace
- **THEN** the command exits non-zero and no account is modified

#### Scenario: Accepted forms

- **WHEN** the host is `envk.example.com`, `envk.example.com:8443`, or `https://envk.example.com`
- **THEN** the stored value is the bare host without the scheme

### Requirement: Identity preservation on host switch

Changing an account's host SHALL keep its device key, account private key,
token, user/org/device ids, default-account selection, and pending local work,
and SHALL clear cached remote state (graph, trust roots, environments and
changesets, fetch timestamps) so the next action fetches from the new host.

#### Scenario: Cache cleared, identity kept

- **WHEN** an account moves to a new host
- **THEN** its token, keys, and ids are unchanged while cached graph and environment state are removed

#### Scenario: Unchanged host

- **WHEN** the requested host equals the account's current host
- **THEN** the core reports `changed: false` and clears no state

### Requirement: CLI-key host immutability

The core SHALL reject an account host switch for CLI-key accounts, whose API
host is embedded in the key string.

#### Scenario: CLI-key account

- **WHEN** the target account is a CLI-key account
- **THEN** the core returns an error and no state changes
