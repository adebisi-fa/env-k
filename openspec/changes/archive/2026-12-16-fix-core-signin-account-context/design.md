# Design

## Context

TS `handlers/sessions.ts` resolves `state.orgUserAccounts[payload.accountId]` in the client `CREATE_SESSION` handler and builds the nested dispatch context with `accountIdOrCliKey: payload.accountId`. The UI's sign-in screen dispatches this action with an optional `hostUrl` but does not pass a context account id, so a fresh browser/desktop session can have `context.accountIdOrCliKey` unset. The Go core used the request context account id for `auth`, `accountPrivkey`, host lookup, verification, env sync, and response snapshot selection, producing `Invalid account`.

## Goals / Non-Goals

**Goals:**
- Match TS `CREATE_SESSION` account resolution and state diffs for both success and failure.
- Keep the pre-dispatch diff baseline tied to the original request context.

**Non-Goals:**
- Change the UI dispatch flow or API wire format.
- Change account handling in unrelated actions.

## Decisions

- Remove the context `accountID` argument from `stateStore.createSession` and read `payload["accountId"]` inside it for all account-scoped work.
- In `handleAction`, set `resultAccountID` from `payload["accountId"]` before invoking `CREATE_SESSION`, and use `resultAccountID` for the failure snapshot too so both success and failure diffs converge the UI on the payload account.
- Keep the regression as an HTTP-level action test with no context account id, asserting the token update appears in response diffs.

## Risks / Trade-offs

- [Payload account ids are unvalidated strings] -> `s.auth(payload.accountId)` returns nil for unknown ids and preserves the existing `Invalid account` failure.
