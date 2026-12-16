# Tasks

## 1. Core create-session account resolution

- [x] 1.1 Add a failing HTTP-level regression test for `CREATE_SESSION` with `payload.accountId` and no context account id.
- [x] 1.2 Resolve `createSession` auth, signing key, host, and state from `payload.accountId`; select success/failure diffs for that account.
- [x] 1.3 Run `go test ./...` in `public/app/client/cli` and confirm all tests pass.
