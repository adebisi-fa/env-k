# Tasks

## 1. Go core token host routing

- [x] 1.1 Update the lifecycle test fixture to parameterize `i_`/`dg_` token prefixes and assert outbound hosts; add device-grant external-auth and CLI `accept-invite` device-grant cases; verify the new regression test fails before the fix.
- [x] 1.2 Decode the email-token host unconditionally for invite and device-grant load/accept flows; verify the lifecycle, external-auth, and CLI command tests pass.

## 2. CLI-key core auth and host storage

- [x] 2.1 Add failing tests for bare `hostUrl`, `cliAuthParams` follow-up API actions, self-hosted CLI-key host routing, and self-hosted CLI-user key suffixes.
- [x] 2.2 Add shared auth lookup for org users and CLI-key accounts, emit `cliAuthParams`, store bare CLI-key hosts, and route host/privkey lookups through the resolved auth; verify `go test` passes.

## 3. Web UI asset serving and cache

- [x] 3.1 Update server UI-serving tests for 404 missing `.map`/`.js` assets and `no-cache` `index.js`; verify tests fail before the handler change.
- [x] 3.2 Update UI handler fallback/cache behavior and align `deploy/web` nginx/header fallback rules; verify Go server tests pass.

## 4. Verification

- [x] 4.1 Run targeted Go core/server test suites and `openspec validate fix-auth-routing-and-ui-assets`; review diff for scope.
