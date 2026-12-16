# Tasks

## 1. Self-update resolution

- [x] 1.1 Add `Options.VersionURL`; resolve explicit override, then pointer, then GitHub API.
- [x] 1.2 Select the maximum matching version instead of the first release-list entry.
- [x] 1.3 Point `envk upgrade` and `envk-source upgrade` at their `env-k.dev` pointer files.
- [x] 1.4 Add tests for unordered release lists and pointer preference.

## 2. Derived version consumers

- [x] 2.1 Make docs-deploy stamping choose the highest version.
- [x] 2.2 Make installer publication-order fallbacks choose the highest version (portable sort).
- [x] 2.3 Make Docker image, desktop bundling, and source sidecar resolution choose the highest version.
- [x] 2.4 Run Go tests and shell syntax checks.
