# Deploying the Go API server (community)

Change: `server-go-port`, task 12.2. The Go server is a drop-in replacement for
the webpack `apicommunity` bundle; the TS server stays available as the parity
oracle until the rollout is signed off.

## Artifact and signature

```bash
VERSION=2.5.0 MINISIGN_SECRET_KEY=/secure/minisign.key \
  scripts/release/build_server.sh    # MINISIGN_PASSWORD unlocks the key in CI
# dist/server/envk-server_<version>_<os>_<arch>.tar.gz (binary envk-server at
# the archive root) and .minisig + SHA256SUMS
```

Verify before installing (fail closed):

```bash
minisign -Vm envk-server_2.5.0_linux_amd64.tar.gz -P "$(sed -n '2p' minisign-server.pub)"
sha256sum -c SHA256SUMS --ignore-missing
```

## Environment

Canonical flag/env reference: https://env-k.dev/reference/server/.

Identical to the TS server: `NODE_ENV`, `COMMUNITY_AUTH_HASH`,
`DATABASE_HOST/PORT/NAME/CREDENTIALS_JSON` (or a `mysql://user:pass@host:port/db`
`DATABASE_URI`), `DEPLOYMENT_TAG`, `EMAIL_TOKEN_EXPIRATION_MS`, `SOCKET_PORT`.
`SMTP_TRANSPORT_JSON` (nodemailer-shaped) + `SENDER_EMAIL` enable transactional
email (verification and recovery tokens); without them the server boots with
email disabled and tokens are read from the verification rows.
`UI_BASE_URL` sets the canonical web UI base used in emailed invitation links
(e.g. `https://envk.example.com/ui`); unset derives `https://<request host>/ui`,
the server's own `/ui/` mount.
`FAILOVER_SIGNING_PUBKEY` (base64 ed25519) enables verification of the
`signedSourceIp` query parameter on `/fetch`; set it when a failover proxy signs
source IPs.

## Flags

Every setting also has a flag; an explicit flag wins over the environment, and
unset flag fields inherit the env value. This matters most for the two JSON
env values: they stay single JSON values in the environment, while the CLI
exposes their fields directly.

| Flag | Env / JSON field |
| --- | --- |
| `-port` | listen port (default 3000) |
| `-socket-port` | `SOCKET_PORT` |
| `-ui-dist` | `ENVK_UI_DIST` |
| `-ui-base-url` | `UI_BASE_URL` |
| `-node-env` | `NODE_ENV` |
| `-community-auth-hash` | `COMMUNITY_AUTH_HASH` |
| `-deployment-tag` | `DEPLOYMENT_TAG` |
| `-email-token-expiration-ms` | `EMAIL_TOKEN_EXPIRATION_MS` |
| `-failover-signing-pubkey` | `FAILOVER_SIGNING_PUBKEY` |
| `-database-uri` | `DATABASE_URI` (conflicts with component flags) |
| `-database-host` / `-database-port` / `-database-name` | same env names |
| `-database-user` / `-database-password` | `DATABASE_CREDENTIALS_JSON` fields |
| `-smtp-host` / `-smtp-port` / `-smtp-secure` | `SMTP_TRANSPORT_JSON` fields |
| `-smtp-user` / `-smtp-pass` | `SMTP_TRANSPORT_JSON` auth fields |
| `-smtp-tls-reject-unauthorized` | `SMTP_TRANSPORT_JSON` `tls.rejectUnauthorized` |
| `-sender-email` | `SENDER_EMAIL` |

`migrate` accepts the `-database-*` flags too:
`envk-server migrate -database-uri mysql://...`.

Secret-bearing flags (`-database-uri`, `-database-password`, `-smtp-pass`,
`-database-user`) are visible in `ps` and service definitions; prefer the env
form (or a 0600 environment file) on shared hosts.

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

The signed CI artifact was deployed through `scripts/release/deploy_server.sh`
and served the full e2e suite; any proxy/DNS switch lives in the deployment
repository.
