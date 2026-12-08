# Server wire-protocol parity harness

Captures the TS server's wire behaviour as golden fixtures and compares the Go
server's output against them. This is the **per-cluster gate** for the
`server-go-port` rewrite: a cluster is done when the Go server's captured
fixtures match the TS baseline through the oracle.

## Components

- `capture.ts` — replays a fixed request set against a running server and writes
  `http.json` / `ws.json` fixtures (normalised: volatile headers dropped + sorted,
  timestamps/UUIDs/tokens → placeholders, raw response bytes kept).
- `compare.ts` — the **parity oracle**. Compares a baseline fixture set (TS) to a
  candidate set (Go) and exits non-zero on any diff.
- `replay/` — a minimal Go server that echoes fixtures byte-for-byte. Used to
  prove the harness itself is deterministic (not part of the port).
- `capture_auth.ts` / `probe_auth.ts` — authenticated-session capture (crypto
  semantics gate; responses carry per-session signatures, so parity there is
  semantic, not byte-level).

## Oracle rules

| Aspect | Comparison |
|---|---|
| status | exact |
| headers | as captured (volatile transport headers already dropped + sorted) |
| JSON body | deep, **order-insensitive** (Go sorts map keys; Node preserves insertion order — key order is not protocol) |
| non-JSON body | byte-for-byte via `rawBody` |

## Usage

```bash
# 1. capture the TS baseline (server on :3014)
npx ts-node scripts/parity-server/capture.ts --port 3014 --out scripts/parity-server/fixtures/

# 2. capture the same surface from the Go server
npx ts-node scripts/parity-server/capture.ts --port <go-port> --out scripts/parity-server/fixtures-go/

# 3. gate
npx ts-node scripts/parity-server/compare.ts \
  --baseline  scripts/parity-server/fixtures/ \
  --candidate scripts/parity-server/fixtures-go/
```

Harness self-check (no Go server needed): start `replay/` on a port, capture
against it, and compare to the baseline — must be `PARITY OK`. Two independent
live captures must also compare clean (determinism).

## Per-cluster gate

For each cluster in `tasks.md`:
1. Extend `capture.ts` with that cluster's request set (actions, REST routes, WS).
2. Capture the TS baseline for it.
3. Implement the cluster in `public/app/server-go`.
4. Capture the same set from the Go server and run `compare.ts` → must be `PARITY OK`.
5. Run the cluster's slice of the jest e2e suite (`public/app/tests`) against the Go server.

A cluster gate compares only the routes that cluster implements — pass the fixture
names with `--only a,b,c` so not-yet-ported routes don't fail the diff.

## Go server

`public/app/server-go` (module `github.com/envkey/envkey/public/app/server-go`).
Run it and capture:

```bash
(cd public/app/server-go && go build -o /tmp/envkey-server-go .)
/tmp/envkey-server-go --port 3002
npx ts-node scripts/parity-server/capture.ts --port 3002 --out scripts/parity-server/fixtures-go/
```

C0 gate (static + error-fallback surface):

```bash
npx ts-node scripts/parity-server/compare.ts \
  --baseline scripts/parity-server/fixtures/ --candidate scripts/parity-server/fixtures-go/ \
  --only health,db-health,root,action-invalid,action-missing-type,fetch-get,fetch-head,route-404
```

`public/app/server-go/internal/server/server_test.go` mirrors these fixtures as
fast `httptest` unit checks (no live server needed).

## e2e behavioral gate

The jest suite (`public/app/tests`) drives the server black-box over HTTPS via
`DOMAIN` — point it at any target (TS server now, Go server per cluster).

Prereqs (worktree): symlink the nested deps + build artifacts the suite needs,
and build the `envkey-source` fetch binary:
```bash
ln -s <main>/public/app/node_modules        public/app/node_modules
ln -s <main>/public/app/core/node_modules   public/app/core/node_modules
ln -s <main>/public/app/core/build          public/app/core/build
bash public/scripts/build_envkey_source     # → public/app/tests/envkey-source
```
Stack must be up: server `:3014`, nginx proxy `:2999` (`start_local_proxy`),
`localdev-community.envkey.com` in `/etc/hosts`. Run:
```bash
cd public/app/tests
DOMAIN=localdev-community.envkey.com:2999 COMMUNITY_AUTH_DEV_ONLY=dev-community-auth \
NODE_TLS_REJECT_UNAUTHORIZED=0 REENCRYPTION_MIN_DELAY=200 REENCRYPTION_JITTER=0 \
../../../node_modules/.bin/jest --runInBand --forceExit
```
Baseline vs the TS server: green except `firewall › environment ips` — the
source-IP firewall test can't work behind the local nginx proxy (the server sees
the proxy IP, not a controllable client IP). Treat that as a known env skip; the
Go server must match the TS baseline on everything else.

### Against the Go server

Leave the TS stack on `:3014`/`:2999` alone and put a second nginx in front of the
Go server, so both are reachable at once and the Go one can be diffed against the
TS baseline:
```bash
mkdir -p /tmp/opencode/nginx-go && cat > /tmp/opencode/nginx-go/default.conf <<'EOF'
server {
    listen 443 ssl;
    ssl_certificate /etc/nginx/certs/localhost.pem;
    ssl_certificate_key /etc/nginx/certs/localhost-key.pem;
    server_name localdev-community.envkey.com;
    client_max_body_size 0;
    location / { proxy_http_version 1.1;
        proxy_set_header Host localdev-community.envkey.com:2998;
        proxy_pass http://172.17.0.1:3111; }
}
EOF
docker run -d --name nginx-go-local -p 2998:443 \
  -v <main>/public/resources/local_proxy/certs:/etc/nginx/certs:ro \
  -v /tmp/opencode/nginx-go:/etc/nginx/conf.d:ro nginx:alpine
```
Then run the Go server on `:3111` with the community env and use
`DOMAIN=localdev-community.envkey.com:2998`. Unimplemented actions answer 404 and
are logged as `unrouted action: envkey/api/...` — `grep 'unrouted action' | sort |
uniq -c` after a full run is the inventory of what the next cluster must port.

## Graph-action patch golden (C5)

`gen_patch_golden.mjs` writes `fixtures-patch/{before,after,patch}.json`: a real
user graph, a mutated copy, and the patch `rfc6902`'s `createPatch` produces
between them. `internal/jsonpatch` is compared against it, so the diff every graph
action answers with is verified against the library rather than against a
transcription of it.

## Permitted-graph fixtures (C3)

`capture_graph.ts` records `getUserGraph(orgGraph, userId, deviceId)` for every
user of a real org — the oracle the Go permitted-graph port diffs against. It
captures the permission-differentiated view (an Org Owner sees every app/env; a
Basic User sees only granted ones), which is the hard part of the graph engine.

```bash
DATABASE_HOST=127.0.0.1 DATABASE_PORT=3309 DATABASE_NAME=envkey_development_community \
DATABASE_CREDENTIALS_JSON='{"user":"root","password":""}' \
TS_NODE_PROJECT=public/app/tests/tsconfig.json \
npx ts-node --transpile-only -r tsconfig-paths/register \
  scripts/parity-server/capture_graph.ts --org <orgId> \
  --out scripts/parity-server/fixtures-graph
```

`fixtures-graph/` is gitignored (dev data). The Go graph test reads a fixture
when present and skips otherwise (same pattern as `DB_INTEGRATION`).

## Notes

- In a git **worktree**, symlink the main checkout's deps first:
  `ln -s <main>/node_modules <worktree>/node_modules` (fixtures and `.auth.json` are gitignored).
- `fixtures/`, `fixtures-replay/`, `.auth.json` are gitignored — regenerate, don't commit.


## Payload capture proxy (`capture_proxy.py`)

For a request the two servers answer differently, run the same jest test
through the TLS proxy against each server and diff the logs:

```bash
TARGET=http://127.0.0.1:3014 LOG=/tmp/opencode/proxy-ts.log \
  setsid python3 scripts/parity-server/capture_proxy.py &   # TS oracle
DOMAIN=localdev-community.envkey.com:2997 ... jest ...       # client through :2997
TARGET=http://127.0.0.1:3111 LOG=/tmp/opencode/proxy-go.log \
  setsid python3 scripts/parity-server/capture_proxy.py &   # Go server
```

It logs `REQ <action> body=...` for env/invite/role actions (including
`BULK_GRAPH_ACTION` sub-actions) and `RESP <action> ... envs.keys=N` summaries.
Keep the forwarded `Host` header at the proxy's host:port — invite/device-grant
tokens embed it, and a mismatch makes the client talk past the proxy.
