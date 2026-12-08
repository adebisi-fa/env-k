# Deploying the Go API server (community)

Change: `server-go-port`, task 12.2. The Go server is a drop-in replacement for
the webpack `apicommunity` bundle; the TS server stays available as the parity
oracle until the rollout is signed off.

## Artifact and signature

```bash
VERSION=2.5.0 MINISIGN_SECRET_KEY=/secure/minisign.key \
  scripts/release/build_server_go.sh    # MINISIGN_PASSWORD unlocks the key in CI
# dist/server-go/envk-server_<version>_<os>_<arch>.tar.gz (binary envk-server at
# the archive root) and .minisig + SHA256SUMS
```

Verify before installing (fail closed):

```bash
minisign -Vm envk-server_2.5.0_linux_amd64.tar.gz -P "$(sed -n '2p' minisign-server.pub)"
sha256sum -c SHA256SUMS --ignore-missing
```

## Environment

Identical to the TS server: `NODE_ENV`, `COMMUNITY_AUTH_HASH`,
`DATABASE_HOST/PORT/NAME/CREDENTIALS_JSON` (or a `mysql://user:pass@host:port/db`
`DATABASE_URI`), `DEPLOYMENT_TAG`, `EMAIL_TOKEN_EXPIRATION_MS`, `SOCKET_PORT`.
`SMTP_TRANSPORT_JSON` (nodemailer-shaped) + `SENDER_EMAIL` enable transactional
email (verification and recovery tokens); without them the server boots with
email disabled and tokens are read from the verification rows.
`FAILOVER_SIGNING_PUBKEY` (base64 ed25519) enables verification of the
`signedSourceIp` query parameter on `/fetch`; set it when a failover proxy signs
source IPs.

## Ports and proxying

- `-port 3000` — HTTP API (`/action`, `/fetch`, `/health`, `/db-health`).
- `-socket-port 3002` (or `SOCKET_PORT`) — WebSocket listener. The proxy must
  forward upgrades with `Upgrade`/`Connection` headers to this port; device
  clients connect to the same public host, and envkey clients authenticate with
  `fetchEnvkeySocketAuthParams`. Both close with 4001 when auth fails.

## Database

The Go binary does **not** run DDL at startup. Run migrations once per deploy
(serialized with `GET_LOCK`, safe to retry):

```bash
envk-server migrate
```

- greenfield: applies the embedded freeze-point `schema.sql` + increments;
- legacy knex DB at `202303110000000_dev_index`: adopted without baseline DDL;
- managed DB: pending increments only.

`scripts/parity-server/schema_diff_check.sh` verifies the Go schema equals the
knex-latest schema (and `NEGATIVE_TEST=1` proves it catches one-sided changes).

## Cutover checklist

1. `go test ./...` with `DB_INTEGRATION=1` and the full jest parity suite green
   against the candidate binary (node, keyable_parents, blocks, orgs, apps,
   invites, devices, cli_users, recovery_keys, firewall, logs,
   import_export_archive, websocket) — the same gate used during the port.
2. Run `envk-server migrate` against a production copy; confirm it reports
   adoption/increments and changes no baseline DDL.
3. Deploy the binary next to the bundle with a signature check; keep the TS
   process as the oracle on the old port.
4. Shift the proxy to the Go port; check `/health`, `/db-health`, one `/fetch`,
   and one org-update WS message.
5. Roll back by pointing the proxy back at the webpack bundle; no data migration
   is required (same schema).

The signed CI artifact was deployed through `scripts/release/deploy_server_go.sh`
and served the full e2e suite; any proxy/DNS switch lives in the deployment
repository.
