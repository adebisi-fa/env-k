# Spec Delta

## ADDED Requirements

### Requirement: Email verification token check parity

The Go API server SHALL register and handle `CHECK_EMAIL_TOKEN_VALID` without authentication, validating an active email-verification row for the normalized email and token without consuming it, and returning the TS response body or error shape.

#### Scenario: Active token accepted

- **WHEN** `CHECK_EMAIL_TOKEN_VALID` receives an email and token matching an active verification row
- **THEN** the server responds 200 with `{"type":"success"}` and leaves the verification row unconsumed

#### Scenario: Invalid token rejected

- **WHEN** the email/token pair does not match an active verification row
- **THEN** the server responds 401 with the `email token invalid` error
