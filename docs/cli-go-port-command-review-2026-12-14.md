# Go CLI Port — Command-Surface Review (2026-12-14)

Fresh mechanical review answering the report that "some CLI commands are not
implemented or stubbed out in the Go port." Ground truth is the frozen
TypeScript 2.5.0 oracle source (`public/app/client/cli-ts/src/commands`), not
the checked-in gate fixture.

## Method

- TS tree extracted from source: 108 command paths (groups, leaves, aliases,
  long options, positional args) plus 15 top-level aliases from `aliases.ts`
  and 7 global options from `cmd.ts`.
- Go tree dumped from the live cobra command tree (throwaway test, deleted):
  132 paths including fork additions.
- Path/alias/flag comparison; stub-marker grep across `internal/cmd` and
  `internal/coreproc/server`; runtime probes of the built binary for
  default-subcommand (`$0`) dispatch and auto-mode error rendering.

## Verdict

**No TypeScript command is missing from the Go CLI.** Every TS path resolves in
Go by path or alias, including all top-level aliases (`set`, `show`, `sign-in`,
`checkout`, `invite`, `authorize-device`, …) and every group's `$0` default.
The reported "not implemented" impression traces to four real but narrower
findings, one of which is a genuine usability gap.

## F1 — Interactive selection prompts not ported (Medium) — FIXED 2026-12-14

Re-verification during the fix found the original scope was overstated:
`org delete` (type-name confirmation), `org require-lockout` (minutes input),
`accounts accept-invite` (token passwords), `accounts set-default-device-name`,
`accounts forget` (confirm), `envs commit`/`envs reset` (confirms), and the
versions version/commit-number inputs **already prompted** in Go. The genuine
gaps, now ported, were:

| Command | Prompt added |
| --- | --- |
| `envs list`, `envs show` | app/block select ("Choose an app or block (type to search):") |
| `envs set` | app/block select, environment select, `KEY=val` text input |
| `envs export` / `envs import` | app select ("App:"), environment select, file-path input |
| `versions` (all subcommands) | app/block select + environment select in `resolveVersionTarget` |
| `branch list` | app/block select ("Select app or block:") + parent environment select |
| `local-keys list`, `servers list` | app select ("Select app:") |
| `accounts set-lockout` | minutes text input when no argument given |

Implementation: `internal/cmd/envsx_prompts.go` ports the TS choice builders
(`getAppChoices`, `getAppAndBlockChoices`, `getEnvironmentChoices`) and routes
every selection through `a.prompter()`, which returns `errMissingArguments` in
auto mode — preserving the faithful TS silent-exit-1 contract for `--json`.
Regression tests: `internal/cmd/envsx_prompts_test.go` (selection chains per
command + auto-mode silence).

Auto-mode (`--json`) silence remains **faithful parity**: TS `failFn` writes
through the disabled console, so TS also prints nothing and exits 1
(`output.go:11-23` documents this mirror).

## F2 — Intentional fork stubs (Low, documented)

| Command | Behavior | Reason |
| --- | --- | --- |
| `hosts destroy` | errors | upstream AWS self-hosted tools not in repo (`hosts.go:29`) |
| `core report-error` | errors | uploads to upstream `error-reports.envkey.com`, not fork-operated (`core.go:80`) |
| sign-in to pending self-hosted deployment | errors | `DEPLOY_SELF_HOSTED` flow not ported (`accountx_accounts.go:25`, `register.go:36`) |
| external auth `github_hosted`/`gitlab_hosted`/`github`/`gitlab`/`google` | errors | **parity**: TS supports SAML only — its `auth.ts` default case throws "not yet supported". Go's SAML path works. Error wording differs from TS. |

## F3 — Frozen oracle contract: `blocks list` (Info) — FIXED 2026-12-14

Root cause: `blocks_cmd/list.ts` was the one command module compiled with
default-import interop (`import R from "ramda"` → `ramda_1.default.sortBy`),
and ramda's CJS build has no `default` export, so the bundle threw
`TypeError … 'sortBy'`. Named imports (`import { pick, prop, sortBy } from
"ramda"`) work in both module modes. Fixed in TS, bundle rebuilt, the
`blocks/list` fixture re-recorded from the fixed oracle, and Go now implements
the intended listing (`runBlocksList` in `blocks.go`, incl. the app prompt for
`--connected/--unconnected` without an app). Deviation from the original frozen
recording accepted (user decision 2026-12-14).

## F4 — Gate blind spot (Medium, process) — FIXED 2026-12-14

`internal/cmd/testdata/command_tree.json` was captured from the **Go** tree,
not the TS oracle: it carried the Go naming (see F5) and omitted group-level
paths, so it was a snapshot test of Go against Go. Now generated from the TS
oracle source by `scripts/parity/gen_command_tree.js` (143 paths: group paths,
group aliases, leaf paths, leaf aliases, top-level `aliases.ts` commands), and
`command_tree_test.go` expands Go aliases into full subtrees (yargs semantics)
and asserts Go ⊇ fixture. Go passes unchanged — every TS path and alias was
already reachable.

## F5 — `people` vs `users` primary naming (Info)

TS primary group is `people` (aliases `person`, `users`, `user`); Go primary is
`users` (aliases `user`, `people`, `person`). Every invocation form resolves in
both; only `--help` ordering differs. Cosmetic — pick one and note it in
compatibility docs.

## Fork additions, not gaps

`core token/rotate-token/install-service/uninstall-service`,
`completion check/install/uninstall`, `envk upgrade`, `whoami`,
`envs pending-reset`, and JSON error objects on parse failures (TS prints
nothing there — Go is strictly more informative).

## Recommended follow-ups

1. ~~Port the F1 interactive prompts~~ — done 2026-12-14 (see F1).
2. Regenerate `command_tree.json` from the TS oracle and gate on Go ⊇ TS.
3. Decide the `people`/`users` primary and record it in
   `docs-site/src/content/docs/compatibility.mdx`.
