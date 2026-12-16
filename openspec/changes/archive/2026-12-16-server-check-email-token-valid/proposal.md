# Proposal

## Why

The Go API server did not register a handler for `CHECK_EMAIL_TOKEN_VALID`, so sign-in/sign-up email token verification failed with the unregistered-action 404 `"No handler matched the API action type"`. The Docker server-image workflow also failed to deploy server releases because the Dockerfile's unauthenticated web-UI version lookup returned GitHub 403.

## What Changes

- Register `CHECK_EMAIL_TOKEN_VALID` on the Go server and validate the active email-verification token without consuming it, matching the TS handler's success and 401 responses.
- Resolve the web UI release version with the authenticated workflow token and pass it to the Docker build so server image builds do not hit the rate-limited unauthenticated API.

## Capabilities

### New Capabilities

### Modified Capabilities

- `api-server-wire-protocol`: Go server handles `CHECK_EMAIL_TOKEN_VALID` with TS response/error parity.

## Impact

- `public/app/server/main.go`, `public/app/server/internal/emailverify/emailverify.go` and tests.
- `.github/workflows/docker-image.yml`.
