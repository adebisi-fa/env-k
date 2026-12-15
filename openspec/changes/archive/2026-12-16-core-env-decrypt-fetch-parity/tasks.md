# Tasks

## 1. Core env decrypt/fetch parity

- [x] 1.1 Add failing regression tests for keys-only LOAD_* responses, untrusted `encryptedById` env/changeset keys, graph-action keys-only prefetch, changeset-only fetch requirements, and preserved `changesetsFetchedAt`.
- [x] 1.2 Decrypt LOAD_INVITE/LOAD_DEVICE_GRANT/LOAD_RECOVERY_KEY keys-only, verify keyables before decrypt, make graph-action prefetch keys-only with changeset requirements, and match TS timestamp clearing.
- [x] 1.3 Run `go test ./...` in `public/app/client/cli` and confirm all tests pass.
