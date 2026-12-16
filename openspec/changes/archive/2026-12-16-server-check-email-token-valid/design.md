# Design

## Context

TS `email_verifications.ts` registers an unauthenticated `CHECK_EMAIL_TOKEN_VALID` handler that reads the active verification row for normalized email and token and returns `{type:"success"}`, or throws `ApiError("email token invalid", 401)`. The Go server had `Create` and a `VerifyToken` helper used by registration/session, but no route or handler for the check action.

## Goals / Non-Goals

**Goals:**
- Match TS check-action auth requirement, response body, and error shape.
- Reuse the active-token validation for `VerifyToken` without changing its consume semantics.

**Non-Goals:**
- Change token expiration or revocation behavior.
- Add cloud-only email actions outside the shared handlers.

## Decisions

- Extract `getActiveEmailVerification`/`activeEmailVerification` mirroring TS's active-row and token-hash checks.
- `Check` returns `{type:"success"}` or `api.Err("email token invalid", 401)` with empty transaction items.
- Register the unauthenticated route in `main.go`.
- In the Docker workflow, resolve `web-ui-v*` with the authenticated GitHub token and pass `UI_VERSION` to the build so no unauthenticated release-list call is made inside Docker.

## Risks / Trade-offs

- [Check does not consume the token] -> Matches TS: consumption happens in `REGISTER` / `CREATE_SESSION`.
