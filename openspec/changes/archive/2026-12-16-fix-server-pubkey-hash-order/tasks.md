# Tasks

## 1. Canonical pubkey hash

- [x] 1.1 Canonicalize `GetPubkeyHashRaw` to TS property order with an empty/malformed fallback.
- [x] 1.2 Add a regression test for TS order, Go-sorted order, and missing signature.
- [x] 1.3 Run `go test ./...` in `public/app/server` and confirm all tests pass.
