# Tasks

## 1. Stale-graph retry

- [x] 1.1 Add a failing HTTP-level regression test that fails the first `BULK_GRAPH_ACTION` with `400 client graph outdated` and expects a refreshed retry.
- [x] 1.2 Implement the TypeScript jitter + session/CLI-key refresh + one re-dispatch around the core action switch.
- [x] 1.3 Run `go test ./...` in `public/app/client/cli` and confirm all tests pass.
