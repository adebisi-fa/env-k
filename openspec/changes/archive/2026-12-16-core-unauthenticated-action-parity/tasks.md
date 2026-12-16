# Tasks

## 1. Core unauthenticated action parity

- [x] 1.1 Add a failing regression test for `CREATE_EMAIL_VERIFICATION` with no account context and a `hostUrl` override.
- [x] 1.2 Allow unauthenticated actions through the proxy without an account and route them through `effectiveHostURL`.
- [x] 1.3 Run `go test ./...` in `public/app/client/cli` and confirm all tests pass.
