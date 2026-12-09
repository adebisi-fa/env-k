# Use-case guides — design (approved 2026-12-09)

**Intent.** Two docs-site guides showing envk through people, not components:
a solo developer protecting their own app, and a team (DevOps / team lead /
dev, each on their own machine) doing the same together. Role assignment and
the normal workflow, done the secure way.

**Approved shape.** New `Guides` sidebar section, two pages:
`guides/solo-developer.mdx`, `guides/team-workflow.mdx`. Each: scenario setup
→ role table (who holds what, and why not more) → numbered walkthrough with
real commands marked by actor → "why this order is the safe one" notes →
anti-patterns box. Team page ends with offboarding.

**Constraints found during recon.**
- Command surface verified against the Go CLI: `apps create`, `envs set`,
  `envs commit`, `envs show`, `local-keys create`, `servers create`,
  `core start`, `whoami`, `devices list`, `apps collaborators`, `versions`,
  `logs`, `rbac org-roles|environment-roles|app-roles`.
- Invites and role *assignment* are web-UI operations (CLI `users`/`teams`
  are list/create only; `apps grant-access` exists but the UI is the primary
  management surface) — guides show the UI there and the CLI where it is real.
- Built-in role names are server-seeded data; pages reference
  `envk rbac ...` instead of hardcoding names.
- Infrastructure steps link to existing install pages; guides never duplicate
  them.

**Left to the writer.** Actor names, scenario app, exact anti-pattern list.
