# Spec Delta

## ADDED Requirements

### Requirement: Core process create-session account resolution

The Go core process SHALL resolve `CREATE_SESSION` authentication and account-scoped state from the action payload's `accountId`, not from the request context's `accountIdOrCliKey`, and SHALL emit success or failure diffs for that payload account while preserving the request-context baseline.

#### Scenario: Sign-in without context account

- **WHEN** the UI dispatches `CREATE_SESSION` with `payload.accountId` and a valid `emailVerificationToken` but no `context.accountIdOrCliKey`
- **THEN** the core signs and sends the session request for that account and returns diffs updating the account token instead of failing with `Invalid account`

#### Scenario: Unknown payload account

- **WHEN** `CREATE_SESSION` names an account id absent from `orgUserAccounts`
- **THEN** the core fails with `Invalid account` and performs no API request
