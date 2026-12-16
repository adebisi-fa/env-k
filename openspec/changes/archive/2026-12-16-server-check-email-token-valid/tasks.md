# Tasks

## 1. Server email token check parity

- [x] 1.1 Add unit and live-MySQL integration tests for active-token validation and the `CHECK_EMAIL_TOKEN_VALID` handler.
- [x] 1.2 Implement `CHECK_EMAIL_TOKEN_VALID` and register the unauthenticated server route.
- [x] 1.3 Fix the Docker server-image workflow to resolve and pass the web UI version with authentication.
- [x] 1.4 Run `go test ./...` in `public/app/server` and the integration check against MySQL.
