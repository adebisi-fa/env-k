# Proposal

## Why

The community API server is the last Node runtime on the fork's server side: it builds to a webpack bundle run under `node`, so it cannot ship as one portable binary and drags the whole Node toolchain into every deploy. The goal is single portable binaries for servers and CLIs; Node SEA was rejected because it cannot cross-compile to macOS/Windows, so a Go rewrite is the only path. The wire-protocol spike (`docs/server-protocol-spike.md`) proved the method — the TS server's responses were captured as deterministic fixtures and replayed byte-for-byte by a Go server — and the server is zero-knowledge (its only crypto is Ed25519 verify/open, sha256, and base58 tokens), so the port is tractable rather than a crypto re-derivation.

## What Changes

- New Go module `public/app/server-go` reimplementing the community API server cluster-by-cluster (foundation → crypto → auth → graph → apps/blocks → envs → fetch → invites/grants → devices/cli → logs → WebSocket), each cluster gated by parity against the TS server before the next ships.
- Wire protocol frozen and byte-compatible: same `POST /action` namespaced-type dispatch, same REST routes (`/health`, `/db-health`, `/`, `/fetch`), same WebSocket message formats, same response bodies and error shapes — existing clients (old desktops, SDKs, envkey-source) keep working with no change.
- The Go server operates on the existing MySQL `objects` EAV schema and data in place — no data migration; the same SQL migrations run unchanged.
- The server's crypto surface (Ed25519 signature verification over the exact signed-payload formats, sha256 pointer hashes, base58 tokens) is reproduced with correct semantics; the server stays zero-knowledge and stores opaque encrypted blobs it never decrypts.
- Cloud-only action types that have no handler in this fork (external auth/SAML/OAuth, SCIM, groups, billing, Vanta, org stats) stay unregistered and return the same 404 — matching current behavior is free parity.
- The TS server stays in-repo as the parity oracle (golden fixtures + the existing jest e2e suite pointed at the Go server) but is no longer the shipped artifact.
- **BREAKING** Distribution switches to a single static Go binary per platform, fork-signed; the webpack bundle and Node runtime are retired from the server artifact.

## Capabilities

### New Capabilities

- `api-server-wire-protocol`: the API server's frozen external contract — action dispatch by namespaced type, the REST surface, auth/crypto verification semantics, WebSocket message formats, response bodies, and error shapes that existing clients depend on, reproduced byte-for-byte (transport) or with correct crypto semantics (auth).
- `api-server-distribution`: the API server ships as a single self-contained static binary per platform with no Node runtime, configured by the existing environment-variable contract, operating on the existing MySQL schema.

### Modified Capabilities

None. The port preserves behavior; the existing client/desktop specs (`core-process-management`, `cli-tool-install`, `desktop-*`) are untouched, and the API server had no prior OpenSpec capability.

## Impact

- **New code**: `public/app/server-go/` (Go module: action dispatch, auth, graph/authz port, EAV db layer, blob-key machinery, fetch hot path, WS server); parity harness `scripts/parity-server/` extended to the full surface; CI cross-compile + signing jobs.
- **Frozen (oracle only)**: `public/app/api` (TS server), the server-reachable slice of `public/app/core` (graph/authz/blob/types), `public/app/tests` (e2e suite, pointed at the Go server via the same `DOMAIN`).
- **Modified**: release CI and `releases/apicommunity/` (serve the Go binary), deploy scripts (static binary + signature check).
- **Sequencing**: starts after `port-cli-to-go` is archived (it shares the interop-tested Go crypto and the parity-tooling pattern); precedes `web-access-core` and `remove-desktop-web-ui`. The wire protocol is byte-frozen throughout — no client-visible change is in scope for this change.
