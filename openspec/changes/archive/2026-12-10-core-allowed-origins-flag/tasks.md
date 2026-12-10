# Tasks

## 1. Implementation

- [x] 1.1 Add `--allowed-origins` to `core start`, `core restart` and `core serve`
- [x] 1.2 Normalize values (scheme defaults to https, lowercase, trailing slash/path dropped) and reject invalid entries before starting
- [x] 1.3 Pass the normalized list to the detached `core serve`; keep `ENVK_CORE_ALLOWED_ORIGINS` as the fallback
- [x] 1.4 Document the flag in CLI README, core-process API and install docs

## 2. Verification

- [x] 2.1 Unit tests: scheme defaulting, path stripping, invalid values (`null`, non-http), empty flag leaves the env in charge, spawned argv
- [x] 2.2 Sandbox: `core start --allowed-origins localhost:39000,http://127.0.0.1:39001` serves the https and explicit-http origins and rejects the mixed variants; the child argv is normalized; env fallback works; invalid values exit 1
- [x] 2.3 Full Go suite green under `-race`
