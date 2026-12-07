# Server Wire-Protocol Parity Spike

Validates that the TS server's wire protocol can be captured as golden fixtures and replayed byte-for-byte against a Go implementation.

**Throwaway code** — the goal is feasibility validation, not production.

## Quick start

1. Start the TS server:
   ```bash
   ./public/scripts/start_api_community_dev
   ```

2. Capture fixtures:
   ```bash
   npx ts-node scripts/parity-server/capture.ts --port 3000 --out scripts/parity-server/fixtures/
   ```

3. Start the replay server:
   ```bash
   cd scripts/parity-server/replay && go run main.go --fixtures ../fixtures/ --port 3001
   ```

4. Replay against the Go server:
   ```bash
   npx ts-node scripts/parity-server/capture.ts --port 3001 --out scripts/parity-server/fixtures-replay/
   ```

5. Diff:
   ```bash
   diff -r scripts/parity-server/fixtures/ scripts/parity-server/fixtures-replay/
   ```

If the diff is empty, the spike succeeds.

## Success criteria

1. Capture script records a representative session with deterministic output
2. Minimal Go replay server echoes the captured fixtures byte-for-byte
3. Fixture set covers the full protocol surface (all REST routes, all WS message types, auth flows, error cases)
4. No hidden stateful behaviors break determinism

## Next steps (if spike succeeds)

1. Draft the `server-go-port` openspec change
2. Build the parity harness (same pattern as the CLI port)
3. Start the rewrite: cluster by cluster, parity gate per cluster
