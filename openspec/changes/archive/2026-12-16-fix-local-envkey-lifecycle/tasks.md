# Tasks

## 1. Local ENVKEY lifecycle

- [x] 1.1 Replace identical auto-generated local keys in `local-keys create --auto` and keep manual keys untouched.
- [x] 1.2 Report a missing `envkey` CLI explicitly in envk-source and keep the cached app key file in that case.
- [x] 1.3 Add CLI and envk-source regression tests.
- [x] 1.4 Document server-bound local ENVKEYs in the set-host guidance and CLI reference.
- [x] 1.5 Run `go test ./...` in `public/app/client/cli` and `public/sdks/envkey-source`.
