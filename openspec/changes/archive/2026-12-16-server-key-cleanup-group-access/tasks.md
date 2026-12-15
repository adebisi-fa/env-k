# Tasks

## 1. Server key cleanup and group access parity

- [x] 1.1 Add failing tests for replaced/accepted device-grant key deletion, app-role/block group resolution, and app key cleanup on role change/delete.
- [x] 1.2 Queue device-grant key hard-deletes, add app user key set-diffs, and port group-based app-role/block connection resolution.
- [x] 1.3 Run `go test ./...` in `public/app/server` and confirm all tests pass.
