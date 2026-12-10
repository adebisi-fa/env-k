# Server CLI flags

## Why

The API server reads its whole configuration from environment variables, and
the two structured settings (`SMTP_TRANSPORT_JSON`, `DATABASE_CREDENTIALS_JSON`)
must stay one-line JSON so existing env files and compose deployments keep
working. Operators running the bare binary or a service unit still want
first-class flags for one-off overrides and migrations. Flatten the JSON only
on the CLI side; keep the env contract unchanged.

## What Changes

- Add flags for the server env surface: `-node-env`, `-community-auth-hash`,
  `-deployment-tag`, `-email-token-expiration-ms`,
  `-failover-signing-pubkey`, `-database-*`, `-smtp-*`, `-sender-email`; keep
  `-port`, `-socket-port`, `-ui-dist`.
- Flat CLI fields for the JSON envs: `-smtp-host/-port/-secure/-user/-pass` and
  `-database-user/-password`. The env forms stay single JSON.
- Explicit flags override the environment; unset flags inherit it. `migrate`
  accepts the `-database-*` flags.
- Document the precedence and the argv-secret trade-off.

## Impact

- `public/app/server/main.go` (FlagSets, merge), `internal/db` (`RawConfig`),
  `internal/email` (`FromValues`), tests, `docs/server-deploy.md`,
  `docs-site/.../install/server.mdx`.
- No change to the env-only container path; `.env.example` is unchanged.
