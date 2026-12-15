# Design

## Context

See `proposal.md`. The Go server ports TS graph actions and authz against the same graph objects and object transaction items. Encrypted-key rows use `encryptedKeys|org|user|device` pkeys and scoped skeys.

## Goals / Non-Goals

**Goals:**
- Match TS encrypted-key cleanup for device grants and app access/deletion.
- Match TS app-role and connected app/block lookup order for group associations.

**Non-Goals:**
- Re-architect group management actions or log summary generation.
- Change the wire response shapes.

## Decisions

- Queue `HardDeleteScopes` for expired/accepted grant key rows, matching TS `hardDeleteEncryptedKeyParams`.
- Reuse `blob.CurrentKeys` + `blob.DiffKeys` for affected users in app actions, scoped by before/after graphs in `c.Prev` and updated `g`.
- Build group-association indexes in `graph.Ctx` and resolve app roles and app-block connections with the same precedence tiers as TS.

## Risks / Trade-offs

- [Group lookup scans associations per call] -> Graphs are loaded per request and small; indexes in `Ctx` keep lookups cheap.
- [Key-diff computes all env parents for affected users] -> Existing `CurrentKeys` helper; matches TS observable deletions without introducing a new scoped resolver.
