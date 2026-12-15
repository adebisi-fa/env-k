# Proposal

## Why

The Go API server differed from the TS server in graph actions that remove key access and in group-based app/block authorization: replaced/accepted device grants and app access/delete actions left encrypted-key rows behind, and app roles or block connections granted through teams/groups were ignored.

## What Changes

- Hard-delete encrypted-key rows for replaced expired device grants and accepted device-grant key material.
- Apply the TS `getCurrentEncryptedKeys` user-key set-diff on app access grant/remove and app delete.
- Resolve direct and group-based app roles (`appUserGroup`, `appGroupUser`, `appGroupUserGroup`) and app-block connections (`appBlockGroup`, `appGroupBlock`, `appGroupBlockGroup`), preserving association precedence and lowest app-role orderIndex.

## Capabilities

### New Capabilities

### Modified Capabilities

- `api-server-wire-protocol`: Go server key cleanup and group-based authorization match TS behavior.

## Impact

- `public/app/server/internal/devices`, `internal/apps`, `internal/graph` and tests.
