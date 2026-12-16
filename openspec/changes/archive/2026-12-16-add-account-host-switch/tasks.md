# Tasks

## 1. Host normalization

- [x] 1.1 Add shared `NormalizeHost` validation with tests for accepted forms and rejected schemes/paths/userinfo.

## 2. Core action

- [x] 2.1 Implement `envkey/client/SET_ACCOUNT_HOST` to update the account host, preserve identity material, keep pending local work, and clear remote cache.
- [x] 2.2 Reject CLI-key/unknown accounts and no-op an unchanged host; cover with unit and HTTP-level tests.

## 3. CLI command

- [x] 3.1 Add `envk accounts set-host` with `--account`/`--org`, `--all`, `--from`, human and JSON output, and argument validation.
- [x] 3.2 Cover single-account, filtered bulk, invalid host, and flag-conflict paths with fake-core tests.

## 4. Documentation and verification

- [x] 4.1 Document the command, migration limits, and the stale-graph retry in the CLI README and CLI reference.
- [x] 4.2 Run `go test ./...` in `public/app/client/cli` and confirm all tests pass.
