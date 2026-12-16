# Design

## Context

TS `handler.ts` only requires `getAuth` when `actionParams.authenticated` is true. `CREATE_EMAIL_VERIFICATION` and `CHECK_EMAIL_TOKEN_VALID` omit it, so the UI can dispatch them with no `accountIdOrCliKey` and an optional `hostUrl`. The Go proxy checked `ensureAccount(accountID)` for every action and pinned unauthenticated requests to `s.hostURL(accountID)`, which falls back to cloud when the account id is empty.

## Goals / Non-Goals

**Goals:**
- Match TS dispatch behavior for unauthenticated actions with or without an account context.
- Match TS host precedence for unauthenticated actions.

**Non-Goals:**
- Change authenticated-action behavior or API server wire formats.
- Change the UI dispatch flow.

## Decisions

- Restrict the pointer-account requirement in `proxyGraphAction` to `!spec.unauthenticated`.
- Use `effectiveHostURL(accountID)` for unauthenticated action posting so `context.hostUrl` wins, then the account's stored host, then the default host.
- Keep the graph-update branch nil-safe when no account slice exists.

## Risks / Trade-offs

- [Unauthenticated action with a non-empty unknown account id creates an empty account slice] -> Matches existing Go account-state initialization; no graph action currently uses the unauthenticated path.
