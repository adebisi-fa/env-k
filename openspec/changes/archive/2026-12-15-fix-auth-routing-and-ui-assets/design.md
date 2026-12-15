# Design

## Context

See `proposal.md`. The Go core has separate synthetic tests for lifecycle and auth handlers, while the TS e2e suites drive the Go API server with the TS client core. The hosted UI is served by the Go server's `/ui/` handler; static files are unhashed except fonts, and the server image is the production deployment path.

## Goals / Non-Goals

**Goals:**
- Match TS host routing for all email-token flows and CLI-key account authentication.
- Prevent missing assets and stale `index.js` caches from producing misleading browser errors.
- Add regression tests at the handler/core boundary where the bugs were masked.

**Non-Goals:**
- Re-architect the web UI build to content-hash `index.js`; revalidation is sufficient for now.
- Change server-side API action auth formats; the Go server already accepts `cliAuthParams`.
- Add work for pending self-hosted deployments or V1 upgrade flows.

## Decisions

- Decode the token's host segment unconditionally for keyable flows; token prefix only selects invite versus device-grant action types. This mirrors `core_process/src/handlers/devices.ts` and `invites.ts`.
- Introduce an account-auth lookup that checks `orgUserAccounts` then `cliKeyAccounts[sha256(cliKey)]`, mirroring `getAuth`. `signedAuthParams` branches on auth type: users sign `[token, userId, orgId, deviceId]`; CLI keys sign `[userId, orgId]` and emit `cliAuthParams`.
- Store the bare API host in CLI-key auth state (`parts[2]` or default host), matching TS; prepend `https://` only at request construction.
- In the UI handler, only apply SPA fallback for extensionless paths (plus `/ui/` and `/ui/index.html`); missing files with extensions return 404. Mark unhashed `index.js` as no-cache while keeping long cache for hashed fonts. Mirror fallback/cache rules in `deploy/web` config.
- Parameterize test fixtures by token prefix and assert outbound host/auth type so copy-pasted fixtures cannot mask routing errors.

## Risks / Trade-offs

- [CLI-key auth fallback touches shared account helpers] -> Scope lookup to auth/host/privkey helper paths and cover with follow-up action tests; avoid changing account enumeration.
- [UI deep links rely on fallback] -> Keep extensionless SPA fallback and test existing route behavior.
- [Existing cached old `index.js` in browsers] -> New headers apply on next fetch; users may need one refresh, after which unhashed JS revalidation prevents recurrence.
